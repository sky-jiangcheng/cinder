package service

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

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

	skillScriptTimeout   = 60 * time.Second
	skillMaxScriptArgs   = 16
	skillMaxArgBytes     = 2048
	skillMaxOutputBytes  = 256 << 10 // per stream, before truncation
	skillMaxAuditOutput  = 4 << 10   // excerpt stored in skill_runs
	skillMaxRunListLimit = 100
)

var (
	skillNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	skillLinkPattern = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
)

// skillAssetEntry is one staged package file: its slash-separated path relative
// to the package root and its bytes. Shared by the zip import and the local
// directory import paths so the staging/security rules are applied once.
type skillAssetEntry struct {
	rel  string
	data []byte
}

// skillAssetExts is the S1 import allowlist. Executables and native binaries
// are rejected at the boundary even though S1 never executes anything. Image
// formats are non-executable assets (icons, diagrams) that real third-party
// packages ship under assets/; they are kept alongside the docs and scripts.
var skillAssetExts = map[string]bool{
	".md": true, ".py": true, ".json": true, ".yaml": true,
	".csv": true, ".html": true, ".txt": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true,
	".svg": true, ".webp": true, ".ico": true, ".avif": true,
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

	// macOS Finder creates __MACOSX/ AppleDouble metadata alongside real
	// entries. They carry no skill content and would otherwise look like a
	// second top-level directory with disallowed "._" extensions.
	isAppleDouble := func(clean string) bool {
		return clean == "__MACOSX" || strings.HasPrefix(clean, "__MACOSX/") ||
			(strings.HasPrefix(path.Base(clean), "._") && !strings.HasPrefix(path.Base(clean), "._."))
	}

	// Standard Agent Skills zips may carry either one wrapper directory
	// (<name>/SKILL.md) or a flat root (SKILL.md at the archive root). Both
	// are accepted; multiple real wrapper directories are still rejected.
	flat := false
	for _, f := range zr.File {
		clean := path.Clean(f.Name)
		if isAppleDouble(clean) || f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") {
			continue
		}
		if !strings.Contains(clean, "/") {
			flat = true
			break
		}
	}

	entries := []skillAssetEntry{}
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
		if isAppleDouble(clean) {
			continue
		}
		parts := strings.Split(clean, "/")
		if !flat {
			if top == "" {
				top = parts[0]
			} else if parts[0] != top {
				return db.SkillRecord{}, fmt.Errorf("skill zip has multiple top-level directories: %q and %q", top, parts[0])
			}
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
		rel := clean
		if !flat {
			rel = strings.TrimPrefix(clean, top+"/")
		}
		entries = append(entries, skillAssetEntry{rel: rel, data: data})
	}
	if len(entries) == 0 {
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
		return db.SkillRecord{}, fmt.Errorf("skill zip is missing SKILL.md")
	}
	name, description, version, err := parseSkillFrontmatter(skillMD)
	if err != nil {
		return db.SkillRecord{}, err
	}
	if !flat && name != top {
		return db.SkillRecord{}, fmt.Errorf("SKILL.md frontmatter name %q does not match top-level directory %q", name, top)
	}

	return s.installSkillPackage(entries, name, description, version, sha, "", "")
}

// installSkillPackage stages the collected asset entries into the skills root,
// replaces any existing package of the same name, and persists metadata. The
// caller has already parsed SKILL.md and applied its own source-specific
// validation (zip layout vs. local directory). source/source_path record
// provenance; both are empty for a zip import.
func (s *Service) installSkillPackage(entries []skillAssetEntry, name, description, version, sha, source, sourcePath string) (db.SkillRecord, error) {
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

	rec := db.SkillRecord{
		Name: name, Description: description, Version: version, SHA256: sha,
		Enabled: true, Source: source, SourcePath: sourcePath,
	}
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
	// The conversation workspace belongs to the package too: removing it keeps
	// an uninstall complete. Best-effort — a missing directory is not an error.
	if ws, werr := s.skillWorkspaceDir(name); werr == nil {
		_ = os.RemoveAll(ws)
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
	b.WriteString("\nAvailable imported skills (use skill_list_files / skill_read_file to inspect their assets; when selected, that skill's SKILL.md is injected below; scripts/*.py can only be run via skill_run_script after the user enables script permission for that package in Settings):\n")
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
	_ = db.TouchSkillUsed(s.db, name)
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
		if strings.HasPrefix(target, "scripts/") && strings.HasSuffix(target, ".py") {
			return fmt.Sprintf("%s (package path: %s, run with skill_run_script after script permission is enabled in Settings; never run shell commands)", sub[1], target)
		}
		return fmt.Sprintf("%s (package path: %s, read with skill_read_file)", sub[1], target)
	})
	gate := ""
	if manifest, merr := s.skillManifest(name); merr == nil && manifest.HasGate() {
		gate = fmt.Sprintf(" This package has an approval gate: run only %s until the user confirms an approval card in Settings → Skills; no external updates or source inspection before confirmation. Use skill_prepare_plan to create that pending card (it never approves anything itself) and ask the user to confirm it in Settings → Skills.", manifest.EntryScript())
	}
	return fmt.Sprintf("\nSelected skill: %s. Follow its methodology; relative references are package paths, not local files. Never invoke shell python commands: use skill_run_script for scripts/*.py.%s\n%s\n%s\n",
		name, gate, rewritten, skillWorkspaceGuide(name))
}

// skillWorkspaceGuide is the console-side capability contract appended to
// every selected skill (ADR-0098). The Anthropic-style SKILL.md was written for
// an agent that has a filesystem and a shell; Cinder's conversation only has
// the tools below, so the prompt spells out the replacement for "write the
// report to a directory": compress into the skill workspace, then finish via
// skill_write_report, and keep the chat reply a summary.
func skillWorkspaceGuide(name string) string {
	return "Console capabilities for this skill (use them to satisfy the skill's report requirements):\n" +
		"- Information compression: tool results over ~12 KiB are compressed (head + tail); long material must not be pasted into the chat reply. " +
		"Use skill_write_file to save condensed working notes and structured intermediate results (e.g. notes.md, findings.json) in the skill workspace, " +
		"and skill_read_workspace_file / skill_list_workspace_files to recall them on later rounds or later turns.\n" +
		"- File generation: files written with skill_write_file live under the skill's workspace. To produce the report, call skill_write_report with the structured results once the approval card is approved; " +
		"Cinder writes the whitelisted report files into its managed report directory (replacing any hard-coded report path in the skill text), redacts secrets and derives manifest.json from the approved card. " +
		"Do not hand-write manifest.json or paste the whole report into chat.\n" +
		"- Final answer: give the report directory/files, summarize the key confirmed results and open conditions, state what was actually covered, updated or blocked, and point to the workspace notes instead of dumping raw tool logs."
}

// SkillRunResult is the bounded outcome of one S2 script execution.
type SkillRunResult struct {
	Skill      string   `json:"skill"`
	Script     string   `json:"script"`
	Args       []string `json:"args"`
	ExitCode   int      `json:"exit_code"`
	Stdout     string   `json:"stdout"`
	Stderr     string   `json:"stderr"`
	DurationMs int64    `json:"duration_ms"`
	Truncated  bool     `json:"truncated"`
	TimedOut   bool     `json:"timed_out"`
}

type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (w *cappedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	room := w.limit - w.buf.Len()
	if room > 0 {
		chunk := p
		if len(chunk) > room {
			chunk = chunk[:room]
			w.truncated = true
		}
		_, _ = w.buf.Write(chunk)
	} else if n > 0 {
		w.truncated = true
	}
	return n, nil
}

// ToggleSkillScripts grants or revokes script execution for one imported
// package. It is always off on import and upgrade; enabling it is a human
// decision made in Settings.
func (s *Service) ToggleSkillScripts(name string, allowed bool) error {
	if _, err := s.skillDir(name); err != nil {
		return err
	}
	if _, err := db.GetSkill(s.db, name); err != nil {
		return err
	}
	return db.SetSkillScriptsAllowed(s.db, name, allowed)
}

// ListSkillRuns returns recent audited script invocations.
func (s *Service) ListSkillRuns(limit int) ([]db.SkillRunRecord, error) {
	return db.ListSkillRuns(s.db, limit)
}

// SkillRunScript executes one scripts/*.py file inside an enabled, opted-in
// skill package. No shell is involved: python3 receives the absolute script
// path and an argument slice directly, runs with the skill root as cwd and a
// minimal environment that never inherits AI API keys. Every invocation is
// audited, including blocked and failed ones.
func (s *Service) SkillRunScript(ctx context.Context, name, script string, args []string, source string) (SkillRunResult, error) {
	dir, err := s.skillDir(name)
	if err != nil {
		return SkillRunResult{}, err
	}
	rec, err := db.GetSkill(s.db, name)
	if err != nil {
		return SkillRunResult{}, err
	}
	if !rec.Enabled {
		return SkillRunResult{}, fmt.Errorf("skill %q is disabled", name)
	}
	if !rec.AllowScripts {
		return SkillRunResult{}, fmt.Errorf("skill %q has script execution disabled; enable it in Settings → Skills", name)
	}
	clean := path.Clean(strings.ReplaceAll(strings.TrimSpace(script), "\\", "/"))
	if !strings.HasPrefix(clean, "scripts/") || !strings.HasSuffix(clean, ".py") || strings.Contains(clean, "..") {
		return SkillRunResult{}, fmt.Errorf("script %q must be a .py file under scripts/", script)
	}
	// A gated package may only run its declared read-only entry script until the
	// newest card is human-approved (ADR-0099). The entry script comes from the
	// manifest, not a hardcoded filename. Enforced here, not only in the prompt.
	manifest, merr := s.skillManifest(name)
	if merr == nil && manifest.HasGate() && clean != manifest.EntryScript() {
		approved, err := s.hasApprovedApproval(name)
		if err != nil {
			return SkillRunResult{}, err
		}
		if !approved {
			return SkillRunResult{}, fmt.Errorf("skill %q requires a confirmed approval card in Settings before running %s", name, clean)
		}
	}
	target := filepath.Join(dir, filepath.FromSlash(clean))
	check, err := filepath.Rel(dir, target)
	if err != nil || check == ".." || strings.HasPrefix(check, ".."+string(filepath.Separator)) {
		return SkillRunResult{}, fmt.Errorf("script %q is outside the skill package", script)
	}
	info, err := os.Stat(target)
	if err != nil {
		return SkillRunResult{}, err
	}
	if info.IsDir() || info.Size() > skillMaxReadFileBytes {
		return SkillRunResult{}, fmt.Errorf("script %q is a directory or too large", script)
	}
	if len(args) > skillMaxScriptArgs {
		return SkillRunResult{}, fmt.Errorf("too many script arguments (limit %d)", skillMaxScriptArgs)
	}
	for _, a := range args {
		if len(a) > skillMaxArgBytes || strings.ContainsRune(a, 0) {
			return SkillRunResult{}, fmt.Errorf("invalid script argument")
		}
	}
	if source == "" {
		source = "conversation"
	}
	argv := append([]string{target}, args...)
	runCtx, cancel := context.WithTimeout(ctx, skillScriptTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "python3", argv...)
	cmd.Dir = dir
	// Minimal env: no HOME, no API keys, no inherited proxy credentials.
	// PYTHONIOENCODING/PYTHONUTF8 pin stdout/stderr to UTF-8: on Windows the
	// default console code page is cp1252, so a script printing Chinese
	// (`ensure_ascii=False`) died with UnicodeEncodeError before the JSON
	// contract was ever produced.
	cmd.Env = []string{
		"PATH=/usr/bin:/bin:/usr/local/bin",
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"PYTHONIOENCODING=utf-8",
		"PYTHONUTF8=1",
	}
	var stdout, stderr cappedBuffer
	stdout.limit = skillMaxOutputBytes
	stderr.limit = skillMaxOutputBytes
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	started := time.Now()
	err = cmd.Run()
	res := SkillRunResult{
		Skill:      name,
		Script:     clean,
		Args:       append([]string{}, args...),
		Stdout:     stdout.buf.String(),
		Stderr:     stderr.buf.String(),
		DurationMs: time.Since(started).Milliseconds(),
		Truncated:  stdout.truncated || stderr.truncated,
		TimedOut:   errors.Is(runCtx.Err(), context.DeadlineExceeded),
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		res.ExitCode = 0
	case errors.As(err, &exitErr):
		res.ExitCode = exitErr.ExitCode()
	default:
		res.ExitCode = -1
	}

	excerpt := res.Stdout
	if strings.TrimSpace(excerpt) == "" {
		excerpt = res.Stderr
	}
	if len(excerpt) > skillMaxAuditOutput {
		excerpt = excerpt[:skillMaxAuditOutput] + "\n[truncated]"
	}
	argsJSON, _ := json.Marshal(args)
	_ = db.InsertSkillRun(s.db, db.SkillRunRecord{
		Skill: name, Script: clean, Args: string(argsJSON), ExitCode: res.ExitCode,
		Output: excerpt, DurationMs: res.DurationMs, Source: source,
	})
	_ = db.TouchSkillUsed(s.db, name)

	if err != nil && !errors.As(err, &exitErr) {
		if res.TimedOut {
			return res, fmt.Errorf("skill script %q timed out after %s", clean, skillScriptTimeout)
		}
		return res, fmt.Errorf("skill script %q failed to start: %w", clean, err)
	}
	return res, nil
}

// registerSkillTools exposes the skill asset and restricted execution tools to
// the AI conversation. They stay on the service-internal registry and never
// enter the MCP tool surface (ADR-0079).
func (s *Service) registerSkillTools(reg *aitools.Registry) {
	reg.Register(
		"skill_list_files",
		"List files inside an imported skill package. CALL THIS before skill_read_file or skill_run_script to discover SKILL.md, references/ and scripts/.",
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
		"Read one text file inside an imported skill package (e.g. SKILL.md or references/foo.md). Paths are relative to the package root and cannot escape it. "+
			"Pass offset/limit to page a long file by lines; results over ~12 KiB are compressed, so page through large references instead of relying on the truncated middle.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":   map[string]any{"type": "string", "description": "Skill package name"},
				"path":   map[string]any{"type": "string", "description": "File path relative to the skill package root"},
				"offset": map[string]any{"type": "number", "description": "Optional 1-based first line to return"},
				"limit":  map[string]any{"type": "number", "description": "Optional number of lines to return"},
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
			offset := argInt(args, "offset")
			limit := argInt(args, "limit")
			if offset > 0 || limit > 0 {
				window, startLine, total, truncated := windowLines(content, offset, limit, 0, 4000)
				return map[string]any{
					"name": name, "path": p, "content": window,
					"start_line": startLine, "total_lines": total, "truncated": truncated,
				}, nil
			}
			return map[string]any{"name": name, "path": p, "content": content}, nil
		},
	)
	reg.Register(
		"skill_run_script",
		"Run one scripts/*.py file inside an imported skill package with a minimal environment (no shell, no API keys, 60s timeout). Requires the user to enable script permission for this package in Settings; otherwise it returns a permission error. Pass arguments as a string array.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":   map[string]any{"type": "string", "description": "Skill package name"},
				"script": map[string]any{"type": "string", "description": "Script path relative to the skill package root, e.g. scripts/run.py"},
				"args":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Argument list passed to the script"},
				"reason": map[string]any{"type": "string", "description": "Short human-readable reason for running this script"},
			},
			"required": []string{"name", "script"},
		},
		func(ctx context.Context, args map[string]any) (any, error) {
			name, _ := args["name"].(string)
			script, _ := args["script"].(string)
			var argv []string
			if raw, ok := args["args"].([]any); ok {
				for _, v := range raw {
					str, ok := v.(string)
					if !ok {
						return nil, fmt.Errorf("skill_run_script args must be strings")
					}
					argv = append(argv, str)
				}
			}
			return s.SkillRunScript(ctx, name, script, argv, "conversation")
		},
	)
}
