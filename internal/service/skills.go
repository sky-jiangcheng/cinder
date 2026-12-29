package service

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"repotory/internal/aitools"
	"repotory/internal/db"
	"repotory/internal/platform"
)

// Skill packages are data, not code execution: S1 imports and reads them only.
// The limits bound both a malicious zip and an accidental huge archive.
const (
	skillMaxZipBytes       = 20 << 20 // 20 MiB compressed
	skillMaxUnpackBytes    = 50 << 20 // 50 MiB uncompressed
	skillMaxFiles          = 300
	skillMaxReadFileBytes  = 256 << 10 // 256 KiB per skill_read_file call
	skillMaxPromptBytes    = 32 << 10  // 32 KiB SKILL.md injected in a prompt
	skillMaxCatalogEntries = 60
)

var (
	skillNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	skillLinkPattern = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
)

// skillAssetExts is the S1 import allowlist. Executables and native binaries
// are rejected at the boundary even though S1 never executes anything.
var skillAssetExts = map[string]bool{
	".md": true, ".py": true, ".json": true, ".yaml": true,
	".csv": true, ".html": true, ".txt": true,
}

// skillsRoot returns the on-disk root for imported skill packages. Tests
// override skillsDir so they never write into the user's data directory.
func (s *Service) skillsRoot() string {
	if s.skillsDir != "" {
		return s.skillsDir
	}
	return platform.GetSkillsDir()
}

func (s *Service) skillDir(name string) (string, error) {
	if !skillNamePattern.MatchString(name) {
		return "", fmt.Errorf("invalid skill name %q", name)
	}
	return filepath.Join(s.skillsRoot(), name), nil
}

// ImportSkillZip safely unpacks a skill zip into <dataDir>/skills/<name>/ and
// records its metadata in SQLite. The top-level directory and the SKILL.md
// frontmatter name must match; both become the package identity.
func (s *Service) ImportSkillZip(zipPath string) (db.SkillRecord, error) {
	raw, err := os.ReadFile(zipPath)
	if err != nil {
		return db.SkillRecord{}, fmt.Errorf("read skill zip: %w", err)
	}
	if len(raw) == 0 || int64(len(raw)) > skillMaxZipBytes {
		return db.SkillRecord{}, fmt.Errorf("skill zip must be between 1 byte and %d MiB", skillMaxZipBytes>>20)
	}
	sum := sha256.Sum256(raw)
	sha := hex.EncodeToString(sum[:])

	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return db.SkillRecord{}, fmt.Errorf("invalid zip: %w", err)
	}
	if len(zr.File) > skillMaxFiles {
		return db.SkillRecord{}, fmt.Errorf("skill zip has %d files, limit is %d", len(zr.File), skillMaxFiles)
	}

	type entry struct {
		rel  string
		data []byte
	}
	entries := []entry{}
	top := ""
	total := 0
	for _, f := range zr.File {
		name := f.Name
		if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || filepath.IsAbs(name) {
			return db.SkillRecord{}, fmt.Errorf("unsafe zip entry path %q", name)
		}
		clean := path.Clean(name)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return db.SkillRecord{}, fmt.Errorf("unsafe zip entry path %q", name)
		}
		if f.Mode()&os.ModeSymlink != 0 || f.Mode()&fs.ModeIrregular != 0 {
			return db.SkillRecord{}, fmt.Errorf("symlink/special file rejected in skill zip: %q", name)
		}
		parts := strings.Split(clean, "/")
		if top == "" {
			top = parts[0]
		} else if parts[0] != top {
			return db.SkillRecord{}, fmt.Errorf("skill zip has multiple top-level directories: %q and %q", top, parts[0])
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(name, "/") {
			continue
		}
		ext := strings.ToLower(path.Ext(clean))
		if !skillAssetExts[ext] {
			return db.SkillRecord{}, fmt.Errorf("disallowed file extension %q in %q", ext, clean)
		}
		rc, err := f.Open()
		if err != nil {
			return db.SkillRecord{}, fmt.Errorf("open zip entry %q: %w", clean, err)
		}
		data, err := io.ReadAll(io.LimitReader(rc, int64(skillMaxUnpackBytes-total+1)))
		_ = rc.Close()
		if err != nil {
			return db.SkillRecord{}, fmt.Errorf("read zip entry %q: %w", clean, err)
		}
		total += len(data)
		if total > skillMaxUnpackBytes {
			return db.SkillRecord{}, fmt.Errorf("skill zip exceeds %d MiB unpacked", skillMaxUnpackBytes>>20)
		}
		entries = append(entries, entry{rel: strings.TrimPrefix(clean, top+"/"), data: data})
	}
	if top == "" {
		return db.SkillRecord{}, fmt.Errorf("skill zip is empty")
	}

	skillMD := ""
	for _, e := range entries {
		if e.rel == "SKILL.md" {
			skillMD = string(e.data)
			break
		}
	}
	if skillMD == "" {
		return db.SkillRecord{}, fmt.Errorf("skill zip is missing %s/SKILL.md", top)
	}
	name, description, version, err := parseSkillFrontmatter(skillMD)
	if err != nil {
		return db.SkillRecord{}, err
	}
	if name != top {
		return db.SkillRecord{}, fmt.Errorf("SKILL.md frontmatter name %q does not match top-level directory %q", name, top)
	}

	root := s.skillsRoot()
	if err := os.MkdirAll(root, 0750); err != nil {
		return db.SkillRecord{}, fmt.Errorf("create skills dir: %w", err)
	}
	tmp, err := os.MkdirTemp(root, ".import-*")
	if err != nil {
		return db.SkillRecord{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(tmp)
		}
	}()
	for _, e := range entries {
		target := filepath.Join(tmp, filepath.FromSlash(e.rel))
		// Defense in depth: even though entry paths are cleaned above, never
		// write outside the staging directory.
		rel, err := filepath.Rel(tmp, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return db.SkillRecord{}, fmt.Errorf("unsafe skill path %q", e.rel)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
			return db.SkillRecord{}, err
		}
		if err := os.WriteFile(target, e.data, 0640); err != nil {
			return db.SkillRecord{}, err
		}
	}

	dir, err := s.skillDir(name)
	if err != nil {
		return db.SkillRecord{}, err
	}
	backup := ""
	if _, err := os.Stat(dir); err == nil {
		backup, err = os.MkdirTemp(root, ".old-*")
		if err != nil {
			return db.SkillRecord{}, err
		}
		_ = os.Remove(backup) // rename onto an existing path fails on Windows
		if err := os.Rename(dir, backup); err != nil {
			_ = os.RemoveAll(backup)
			return db.SkillRecord{}, fmt.Errorf("replace existing skill %q: %w", name, err)
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		if backup != "" {
			_ = os.Rename(backup, dir)
		}
		return db.SkillRecord{}, fmt.Errorf("install skill %q: %w", name, err)
	}
	committed = true // staging dir has moved to dir; the defer must not delete it

	rec := db.SkillRecord{Name: name, Description: description, Version: version, SHA256: sha, Enabled: true}
	if err := db.UpsertSkill(s.db, rec); err != nil {
		_ = os.RemoveAll(dir)
		if backup != "" {
			_ = os.Rename(backup, dir)
		}
		return db.SkillRecord{}, err
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return db.GetSkill(s.db, name)
}

// parseSkillFrontmatter reads the leading YAML --- block of SKILL.md. Only the
// three scalar fields S1 needs are parsed; no YAML library is pulled in for a
// format whose relevant subset is key: value lines.
func parseSkillFrontmatter(md string) (name, description, version string, err error) {
	scanner := bufio.NewScanner(strings.NewReader(md))
	if !scanner.Scan() || strings.TrimSpace(scanner.Text()) != "---" {
		return "", "", "", fmt.Errorf("SKILL.md is missing YAML frontmatter")
	}
	closed := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "---" {
			closed = true
			break
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(strings.Trim(strings.TrimSpace(val), `"'`))
		switch strings.TrimSpace(key) {
		case "name":
			name = val
		case "description":
			description = val
		case "version":
			version = val
		}
	}
	if err := scanner.Err(); err != nil {
		return "", "", "", err
	}
	if !closed {
		return "", "", "", fmt.Errorf("SKILL.md frontmatter is not closed")
	}
	if !skillNamePattern.MatchString(name) {
		return "", "", "", fmt.Errorf("SKILL.md frontmatter has invalid name %q", name)
	}
	return name, description, version, nil
}

// ListSkills returns imported skill metadata.
func (s *Service) ListSkills(enabledOnly bool) ([]db.SkillRecord, error) {
	return db.ListSkills(s.db, enabledOnly)
}

// ToggleSkill enables or disables a skill without deleting its assets.
func (s *Service) ToggleSkill(name string, enabled bool) error {
	if _, err := s.skillDir(name); err != nil {
		return err
	}
	return db.SetSkillEnabled(s.db, name, enabled)
}

// UninstallSkill deletes both metadata and assets. Metadata goes last so a
// failed DB delete never leaves an invisible directory consuming disk space
// (the leftover is harmless and can be re-imported over).
func (s *Service) UninstallSkill(name string) error {
	dir, err := s.skillDir(name)
	if err != nil {
		return err
	}
	if err := db.DeleteSkill(s.db, name); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// SkillFiles lists the relative paths inside one enabled skill package.
func (s *Service) SkillFiles(name string) ([]string, error) {
	dir, err := s.skillDir(name)
	if err != nil {
		return nil, err
	}
	rec, err := db.GetSkill(s.db, name)
	if err != nil {
		return nil, err
	}
	if !rec.Enabled {
		return nil, fmt.Errorf("skill %q is disabled", name)
	}
	files := []string{}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// SkillReadFile returns one file inside an enabled skill package, bounded in
// size and confined to the package root.
func (s *Service) SkillReadFile(name, rel string) (string, error) {
	dir, err := s.skillDir(name)
	if err != nil {
		return "", err
	}
	rec, err := db.GetSkill(s.db, name)
	if err != nil {
		return "", err
	}
	if !rec.Enabled {
		return "", fmt.Errorf("skill %q is disabled", name)
	}
	clean := path.Clean(strings.ReplaceAll(rel, "\\", "/"))
	if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("path %q is outside the skill package", rel)
	}
	target := filepath.Join(dir, filepath.FromSlash(clean))
	check, err := filepath.Rel(dir, target)
	if err != nil || check == ".." || strings.HasPrefix(check, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q is outside the skill package", rel)
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", err
	}
	if info.IsDir() || info.Size() > skillMaxReadFileBytes {
		return "", fmt.Errorf("skill file %q is a directory or exceeds %d KiB", rel, skillMaxReadFileBytes>>10)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// skillCatalogBlock is the always-on, cheap part of skill injection: name and
// description only. Hundreds of lines of SKILL.md stay out of the prompt until
// the user selects a package for the question.
func (s *Service) skillCatalogBlock() string {
	skills, err := db.ListSkills(s.db, true)
	if err != nil || len(skills) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nAvailable imported skills (use skill_list_files / skill_read_file to inspect their assets; when selected, that skill's SKILL.md is injected below):\n")
	for i, rec := range skills {
		if i >= skillMaxCatalogEntries {
			break
		}
		fmt.Fprintf(&b, "- %s: %s\n", rec.Name, rec.Description)
	}
	return b.String()
}

// skillBodyBlock injects the selected skill's SKILL.md and rewrites its
// relative markdown links into explicit package-path instructions, so the
// model knows references/ and scripts/ are readable through skill_read_file
// rather than as local filesystem paths.
func (s *Service) skillBodyBlock(name string) string {
	if name == "" {
		return ""
	}
	md, err := s.SkillReadFile(name, "SKILL.md")
	if err != nil {
		return ""
	}
	if len(md) > skillMaxPromptBytes {
		md = md[:skillMaxPromptBytes] + "\n[SKILL.md truncated]\n"
	}
	rewritten := skillLinkPattern.ReplaceAllStringFunc(md, func(m string) string {
		sub := skillLinkPattern.FindStringSubmatch(m)
		target := strings.TrimSpace(sub[2])
		if target == "" || strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") ||
			strings.HasPrefix(target, "#") || strings.HasPrefix(target, "/") {
			return m
		}
		return fmt.Sprintf("%s (package path: %s, read with skill_read_file)", sub[1], target)
	})
	return fmt.Sprintf("\nSelected skill: %s. Follow its methodology; relative references are package paths, not local files.\n%s\n", name, rewritten)
}

// registerSkillTools exposes S1's read-only skill asset tools to the AI
// conversation. They stay on the service-internal registry and never enter the
// MCP tool surface (ADR-0079).
func (s *Service) registerSkillTools(reg *aitools.Registry) {
	reg.Register(
		"skill_list_files",
		"List files inside an imported skill package. CALL THIS before skill_read_file to discover SKILL.md, references/ and scripts/. Read-only: S1 never executes scripts.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{"type": "string", "description": "Skill package name (from the always-on available skills list)"},
			},
			"required": []string{"name"},
		},
		func(_ context.Context, args map[string]any) (any, error) {
			name, _ := args["name"].(string)
			files, err := s.SkillFiles(name)
			if err != nil {
				return nil, err
			}
			return map[string]any{"name": name, "files": files}, nil
		},
	)
	reg.Register(
		"skill_read_file",
		"Read one text file inside an imported skill package (e.g. SKILL.md or references/foo.md). Paths are relative to the package root and cannot escape it.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{"type": "string", "description": "Skill package name"},
				"path": map[string]any{"type": "string", "description": "File path relative to the skill package root"},
			},
			"required": []string{"name", "path"},
		},
		func(_ context.Context, args map[string]any) (any, error) {
			name, _ := args["name"].(string)
			p, _ := args["path"].(string)
			content, err := s.SkillReadFile(name, p)
			if err != nil {
				return nil, err
			}
			return map[string]any{"name": name, "path": p, "content": content}, nil
		},
	)
}
