package service

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"repotory/internal/db"
)

// localAgentSkillDirs maps a detected agent to its skills directory relative to
// the user home. Only the top level of each directory is scanned for packages
// carrying a SKILL.md; nested plugin marketplaces are not recursed, so a
// plugin-bundled skill does not show up as a first-party candidate here.
var localAgentSkillDirs = []struct{ agent, rel string }{
	{"claude", ".claude/skills"},
	{"codex", ".codex/skills"},
	{"workbuddy", ".workbuddy/skills"},
	{"dsh", ".dsh/skills"},
	{"opencode", ".opencode/skills"},
	{"cursor", ".cursor/skills"},
	{"trae", ".trae/skills"},
	{"qoder", ".qoder/skills"},
}

// excludedLocalSkills are packages already owned by Cinder/Warden; detecting
// them as third-party candidates would only invite a pointless duplicate import.
var excludedLocalSkills = map[string]bool{"repotory": true}

// LocalSkillCandidate is one skill package discovered on this machine in an
// agent's skills directory. Installed marks whether Cinder already has a
// package of the same name.
type LocalSkillCandidate struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version"`
	Source      string `json:"source"`
	SourcePath  string `json:"source_path"`
	Installed   bool   `json:"installed"`
}

// DiscoverLocalSkills scans the known agent skill directories for packages
// carrying a SKILL.md, parses their frontmatter, and marks any already
// imported in Cinder. Read-only: it never copies, runs or alters the source.
func (s *Service) DiscoverLocalSkills() ([]LocalSkillCandidate, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil, nil
	}
	installed := map[string]bool{}
	if existing, err := s.ListSkills(false); err == nil {
		for _, rec := range existing {
			installed[rec.Name] = true
		}
	}

	byName := map[string]LocalSkillCandidate{}
	for _, loc := range localAgentSkillDirs {
		agentDir := filepath.Join(home, filepath.FromSlash(loc.rel))
		entries, err := os.ReadDir(agentDir)
		if err != nil {
			continue // missing agent directory is not an error
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			pkgDir := filepath.Join(agentDir, entry.Name())
			skillMD, err := os.ReadFile(filepath.Join(pkgDir, "SKILL.md"))
			if err != nil {
				continue // not a skill package
			}
			name, description, version, perr := parseSkillFrontmatter(string(skillMD))
			if perr != nil || excludedLocalSkills[name] {
				continue
			}
			if _, seen := byName[name]; seen {
				continue // keep the first agent that provides this package
			}
			byName[name] = LocalSkillCandidate{
				Name:        name,
				Description: description,
				Version:     version,
				Source:      loc.agent,
				SourcePath:  pkgDir,
				Installed:   installed[name],
			}
		}
	}

	out := make([]LocalSkillCandidate, 0, len(byName))
	for _, c := range byName {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// agentForPath resolves which known agent owns a source package directory, for
// provenance recording. Returns "" when the path is not under a known directory.
func agentForPath(home, sourcePath string) string {
	abs, err := filepath.Abs(sourcePath)
	if err != nil {
		return ""
	}
	for _, loc := range localAgentSkillDirs {
		agentDir := filepath.Join(home, filepath.FromSlash(loc.rel))
		if strings.HasPrefix(abs, agentDir+string(filepath.Separator)) {
			return loc.agent
		}
	}
	return ""
}

// InstallLocalSkill copies a discovered package from a local agent skills
// directory into Cinder's own skills root. It reuses the same asset allowlist,
// path confinement and size limits as the zip import; scripts stay disabled by
// default. An already-imported name is refused so this never silently overwrites
// a package the user has configured.
func (s *Service) InstallLocalSkill(sourcePath string) (db.SkillRecord, error) {
	sourcePath = strings.TrimSpace(sourcePath)
	if sourcePath == "" {
		return db.SkillRecord{}, fmt.Errorf("source path is required")
	}
	info, err := os.Stat(sourcePath)
	if err != nil || !info.IsDir() {
		return db.SkillRecord{}, fmt.Errorf("skill package directory not found: %q", sourcePath)
	}
	skillMDPath := filepath.Join(sourcePath, "SKILL.md")
	skillMD, err := os.ReadFile(skillMDPath)
	if err != nil {
		return db.SkillRecord{}, fmt.Errorf("selected package has no SKILL.md: %q", sourcePath)
	}
	name, description, version, err := parseSkillFrontmatter(string(skillMD))
	if err != nil {
		return db.SkillRecord{}, err
	}
	if existing, err := db.GetSkill(s.db, name); err == nil {
		return db.SkillRecord{}, fmt.Errorf("skill %q is already installed; uninstall it first to replace", existing.Name)
	}

	home, _ := os.UserHomeDir()
	source := agentForPath(home, sourcePath)

	entries, err := collectLocalPackageEntries(sourcePath)
	if err != nil {
		return db.SkillRecord{}, err
	}
	if len(entries) == 0 {
		return db.SkillRecord{}, fmt.Errorf("selected package has no importable files")
	}

	sum := sha256.New()
	for _, e := range entries {
		sum.Write([]byte(e.rel))
		sum.Write(e.data)
	}
	sha := hex.EncodeToString(sum.Sum(nil))

	return s.installSkillPackage(entries, name, description, version, sha, source, sourcePath)
}

// collectLocalPackageEntries walks a source package directory, collecting
// allowlisted files as staged entries. Symlinks, special files and files outside
// the package root are rejected; the same extension allowlist and limits as the
// zip import apply.
func collectLocalPackageEntries(sourcePath string) ([]skillAssetEntry, error) {
	entries := []skillAssetEntry{}
	total := 0
	err := filepath.WalkDir(sourcePath, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink rejected in skill package: %q", p)
		}
		rel, err := filepath.Rel(sourcePath, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == "." || relSlash == ".." || strings.HasPrefix(relSlash, "../") || filepath.IsAbs(rel) {
			return fmt.Errorf("unsafe skill path %q", rel)
		}
		ext := strings.ToLower(path.Ext(relSlash))
		if !skillAssetExts[ext] {
			return fmt.Errorf("disallowed file extension %q in %q", ext, relSlash)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		total += len(data)
		if total > skillMaxUnpackBytes {
			return fmt.Errorf("skill package exceeds %d MiB unpacked", skillMaxUnpackBytes>>20)
		}
		entries = append(entries, skillAssetEntry{rel: relSlash, data: data})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(entries) > skillMaxFiles {
		return nil, fmt.Errorf("skill package has %d files, limit is %d", len(entries), skillMaxFiles)
	}
	return entries, nil
}
