package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"repotory/internal/aitools"
	"repotory/internal/db"
	"repotory/internal/platform"
)

// A skill workspace is the per-skill, model-writable output directory the
// conversation uses for condensed working notes and deliverable files
// (ADR-0098). It is the answer to the console's missing information
// compression and file generation capabilities: instead of pouring long
// analysis into the chat reply, the model writes bounded text files here and
// can re-read them in slices on later rounds or turns.
//
// Everything is confined to <dataDir>/skill-workspaces/<skill>/:
//   - relative paths only, no "..", no drive/UNC forms, depth <= 4
//   - text extensions only (no scripts or executables)
//   - per-file, per-workspace byte caps and a file-count cap
const (
	skillWorkspaceMaxFileBytes  = 256 << 10 // 256 KiB per written file
	skillWorkspaceMaxTotalBytes = 8 << 20   // 8 MiB across one skill workspace
	skillWorkspaceMaxFiles      = 200
	skillWorkspaceMaxDepth      = 4
	skillWorkspaceReadLines     = 400 // default lines returned by one read
	skillWorkspaceReadMaxLines  = 2000
)

// skillWorkspaceExts is the extension allowlist for model-written files. It is
// deliberately narrower than the import allowlist: .py is package code, not a
// conversation deliverable.
var skillWorkspaceExts = map[string]bool{
	".md": true, ".json": true, ".csv": true, ".html": true,
	".txt": true, ".log": true, ".yaml": true, ".yml": true,
}

// SkillArtifact is one file the model generated during an ask: a workspace
// file (Kind "file") or a whitelisted review report directory (Kind "report").
// The console renders these under the answer so deliverables stay visible even
// when the reply itself only summarizes them.
type SkillArtifact struct {
	Kind  string `json:"kind"`
	Skill string `json:"skill"`
	// Path is the workspace-relative path for Kind "file" and the absolute
	// directory for Kind "report".
	Path  string   `json:"path,omitempty"`
	Dir   string   `json:"dir,omitempty"`
	Files []string `json:"files,omitempty"`
	Bytes int      `json:"bytes,omitempty"`
}

// artifactSource is implemented by tool results that produce user-visible
// files, so recordingCaller can collect artifacts without re-parsing JSON.
type artifactSource interface {
	artifacts() []SkillArtifact
}

// SkillWorkspaceFile is the result of one skill_write_file call.
type SkillWorkspaceFile struct {
	Skill     string `json:"skill"`
	Path      string `json:"path"`
	Bytes     int    `json:"bytes"`
	Workspace string `json:"workspace"`
}

func (f SkillWorkspaceFile) artifacts() []SkillArtifact {
	return []SkillArtifact{{
		Kind: "file", Skill: f.Skill, Path: f.Path, Dir: f.Workspace, Bytes: f.Bytes,
	}}
}

// SkillWorkspaceContent is one line-windowed read of a workspace file.
type SkillWorkspaceContent struct {
	Skill      string `json:"skill"`
	Path       string `json:"path"`
	Content    string `json:"content"`
	StartLine  int    `json:"start_line"`
	TotalLines int    `json:"total_lines"`
	Truncated  bool   `json:"truncated"`
}

// SkillWorkspaceEntry is one row of skill_list_workspace_files.
type SkillWorkspaceEntry struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

// SkillWorkspaceList is the result of skill_list_workspace_files.
type SkillWorkspaceList struct {
	Skill     string                `json:"skill"`
	Workspace string                `json:"workspace"`
	Files     []SkillWorkspaceEntry `json:"files"`
}

// skillReportToolResult is the chat-tool shape of SkillWriteReport. It carries
// the skill name (SkillReportResult does not) so the artifact collector can
// attribute the directory without re-parsing arguments.
type skillReportToolResult struct {
	Skill    string   `json:"skill"`
	Dir      string   `json:"dir"`
	Files    []string `json:"files"`
	Manifest string   `json:"manifest"`
}

func (r skillReportToolResult) artifacts() []SkillArtifact {
	return []SkillArtifact{{
		Kind: "report", Skill: r.Skill, Path: r.Dir, Dir: r.Dir, Files: r.Files,
	}}
}

// skillPlanToolResult is the chat-tool shape of SkillPreparePlan: the card id
// and the parsed plan, so the model can present the confirmation summary
// without decoding plan_json itself.
type skillPlanToolResult struct {
	PlanID int64          `json:"plan_id"`
	Status string         `json:"status"`
	Skill  string         `json:"skill"`
	Plan   map[string]any `json:"plan"`
}

func (s *Service) skillWorkspaceRoot() string {
	if s.workspacesDir != "" {
		return s.workspacesDir
	}
	return platform.GetSkillWorkspacesDir()
}

func (s *Service) skillWorkspaceDir(name string) (string, error) {
	if _, err := s.skillDir(name); err != nil {
		return "", err
	}
	return filepath.Join(s.skillWorkspaceRoot(), name), nil
}

// requireEnabledSkill is the shared precondition for the workspace tools: the
// package must exist and be enabled.
func (s *Service) requireEnabledSkill(name string) (db.SkillRecord, error) {
	if _, err := s.skillDir(name); err != nil {
		return db.SkillRecord{}, err
	}
	rec, err := db.GetSkill(s.db, name)
	if err != nil {
		return db.SkillRecord{}, err
	}
	if !rec.Enabled {
		return db.SkillRecord{}, fmt.Errorf("skill %q is disabled", name)
	}
	return rec, nil
}

// skillWorkspaceTarget validates a workspace-relative path and resolves it to
// an absolute path inside the skill's workspace. It rejects escapes,
// non-text extensions and over-deep trees before any filesystem access.
func (s *Service) skillWorkspaceTarget(name, rel string) (workspace, cleanRel, target string, err error) {
	if _, err := s.requireEnabledSkill(name); err != nil {
		return "", "", "", err
	}
	workspace, err = s.skillWorkspaceDir(name)
	if err != nil {
		return "", "", "", err
	}
	raw := strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return "", "", "", fmt.Errorf("path %q is outside the skill workspace", rel)
		}
	}
	clean := path.Clean(raw)
	if clean == "" || clean == "." || clean == ".." ||
		strings.HasPrefix(clean, "/") || strings.Contains(clean, ":") {
		return "", "", "", fmt.Errorf("path %q is outside the skill workspace", rel)
	}
	if depth := strings.Count(clean, "/") + 1; depth > skillWorkspaceMaxDepth {
		return "", "", "", fmt.Errorf("path %q is nested too deeply (limit %d levels)", rel, skillWorkspaceMaxDepth)
	}
	if !skillWorkspaceExts[strings.ToLower(path.Ext(clean))] {
		return "", "", "", fmt.Errorf("path %q must use a text extension (%s)", rel, ".md .json .csv .html .txt .log .yaml")
	}
	target = filepath.Join(workspace, filepath.FromSlash(clean))
	check, relErr := filepath.Rel(workspace, target)
	if relErr != nil || check == ".." || strings.HasPrefix(check, ".."+string(filepath.Separator)) {
		return "", "", "", fmt.Errorf("path %q is outside the skill workspace", rel)
	}
	return workspace, clean, target, nil
}

// checkSkillWorkspaceQuota enforces the per-workspace byte and file-count caps
// before a write lands. The file being replaced does not count against either
// cap.
func (s *Service) checkSkillWorkspaceQuota(workspace, rel string, newBytes int64, replacing bool) error {
	var total int64
	count := 0
	_ = filepath.WalkDir(workspace, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		relPath, rerr := filepath.Rel(workspace, p)
		if rerr != nil {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".tmp") || filepath.ToSlash(relPath) == rel {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		count++
		total += info.Size()
		return nil
	})
	if !replacing && count >= skillWorkspaceMaxFiles {
		return fmt.Errorf("skill workspace already has %d files (limit %d)", count, skillWorkspaceMaxFiles)
	}
	if total+newBytes > skillWorkspaceMaxTotalBytes {
		return fmt.Errorf("skill workspace would exceed %d MiB; delete or overwrite existing files first", skillWorkspaceMaxTotalBytes>>20)
	}
	return nil
}

// SkillWorkspaceWrite writes (or appends to) one text file inside the skill's
// workspace. Content is written atomically through a temp file rename so a
// failed write never leaves a half file for the next round to read.
func (s *Service) SkillWorkspaceWrite(name, rel, content string, appendMode bool) (SkillWorkspaceFile, error) {
	workspace, clean, target, err := s.skillWorkspaceTarget(name, rel)
	if err != nil {
		return SkillWorkspaceFile{}, err
	}
	data := []byte(content)
	if len(data) > skillWorkspaceMaxFileBytes {
		return SkillWorkspaceFile{}, fmt.Errorf("content exceeds %d KiB per file", skillWorkspaceMaxFileBytes>>10)
	}
	_, statErr := os.Stat(target)
	replacing := statErr == nil
	if replacing {
		info, ierr := os.Stat(target)
		if ierr != nil {
			return SkillWorkspaceFile{}, ierr
		}
		if info.IsDir() {
			return SkillWorkspaceFile{}, fmt.Errorf("path %q is a directory", rel)
		}
		if appendMode {
			existing, rerr := os.ReadFile(target)
			if rerr != nil {
				return SkillWorkspaceFile{}, rerr
			}
			if len(existing)+len(data) > skillWorkspaceMaxFileBytes {
				return SkillWorkspaceFile{}, fmt.Errorf("append would exceed %d KiB per file", skillWorkspaceMaxFileBytes>>10)
			}
			data = append(existing, data...)
		}
	}
	if err := s.checkSkillWorkspaceQuota(workspace, clean, int64(len(data)), replacing); err != nil {
		return SkillWorkspaceFile{}, err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return SkillWorkspaceFile{}, err
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o640); err != nil {
		return SkillWorkspaceFile{}, err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return SkillWorkspaceFile{}, err
	}
	return SkillWorkspaceFile{Skill: name, Path: clean, Bytes: len(data), Workspace: workspace}, nil
}

// windowLines slices text to a 1-based line window [offset, offset+limit).
// limit<=0 falls back to defaultLimit, and defaultLimit<=0 means "all lines".
// Returns the window, the 1-based start line, the total line count and whether
// later lines were cut off.
func windowLines(content string, offset, limit, defaultLimit, maxLimit int) (out string, startLine, total int, truncated bool) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	total = len(lines)
	if offset < 1 {
		offset = 1
	}
	if limit <= 0 {
		if defaultLimit <= 0 {
			limit = total
		} else {
			limit = defaultLimit
		}
	}
	if maxLimit > 0 && limit > maxLimit {
		limit = maxLimit
	}
	start := offset - 1
	if start > total {
		start = total
	}
	end := start + limit
	if end < total {
		truncated = true
	} else {
		end = total
	}
	return strings.Join(lines[start:end], "\n"), start + 1, total, truncated
}

// SkillWorkspaceRead returns a line window of one workspace file so a large
// notes/report draft can be recalled in slices instead of flooding the context.
func (s *Service) SkillWorkspaceRead(name, rel string, offset, limit int) (SkillWorkspaceContent, error) {
	_, clean, target, err := s.skillWorkspaceTarget(name, rel)
	if err != nil {
		return SkillWorkspaceContent{}, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return SkillWorkspaceContent{}, err
	}
	if info.IsDir() {
		return SkillWorkspaceContent{}, fmt.Errorf("path %q is a directory", rel)
	}
	if info.Size() > skillWorkspaceMaxFileBytes {
		return SkillWorkspaceContent{}, fmt.Errorf("workspace file %q exceeds %d KiB", rel, skillWorkspaceMaxFileBytes>>10)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		return SkillWorkspaceContent{}, err
	}
	content, startLine, total, truncated := windowLines(string(raw), offset, limit, skillWorkspaceReadLines, skillWorkspaceReadMaxLines)
	return SkillWorkspaceContent{
		Skill: name, Path: clean,
		Content:    content,
		StartLine:  startLine,
		TotalLines: total,
		Truncated:  truncated,
	}, nil
}

// SkillWorkspaceList lists the files currently in one skill's workspace.
func (s *Service) SkillWorkspaceList(name string) (SkillWorkspaceList, error) {
	if _, err := s.requireEnabledSkill(name); err != nil {
		return SkillWorkspaceList{}, err
	}
	workspace, err := s.skillWorkspaceDir(name)
	if err != nil {
		return SkillWorkspaceList{}, err
	}
	out := SkillWorkspaceList{Skill: name, Workspace: workspace, Files: []SkillWorkspaceEntry{}}
	if _, err := os.Stat(workspace); err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return SkillWorkspaceList{}, err
	}
	err = filepath.WalkDir(workspace, func(p string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() || strings.HasSuffix(d.Name(), ".tmp") {
			return werr
		}
		rel, rerr := filepath.Rel(workspace, p)
		if rerr != nil {
			return rerr
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		out.Files = append(out.Files, SkillWorkspaceEntry{Path: filepath.ToSlash(rel), Bytes: info.Size()})
		return nil
	})
	if err != nil {
		return SkillWorkspaceList{}, err
	}
	sort.Slice(out.Files, func(i, j int) bool { return out.Files[i].Path < out.Files[j].Path })
	return out, nil
}

// latestApprovedSkillPlan resolves the card a report write should attach to:
// the newest card for this skill must be approved. A pending/rejected latest
// card refuses the write, matching the cross-round re-confirmation rule.
func (s *Service) latestApprovedSkillPlan(name string) (int64, error) {
	plans, err := db.ListSkillPlans(s.db, "", 100)
	if err != nil {
		return 0, err
	}
	for _, p := range plans {
		if p.Skill != name {
			continue
		}
		if p.Status == "approved" {
			return p.ID, nil
		}
		return 0, fmt.Errorf("latest plan card #%d for skill %q is %s; ask the user to confirm it in Settings → Skills before writing the report", p.ID, name, p.Status)
	}
	return 0, fmt.Errorf("no branch-plan approval card exists for skill %q; prepare one with skill_prepare_plan and have the user confirm it in Settings → Skills", name)
}

func argText(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return strings.TrimSpace(v)
}

func argInt(args map[string]any, key string) int {
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	}
	return 0
}

// registerSkillWorkspaceTools registers the conversation's file-generation
// tools: the skill workspace (write/read/list), plan-card preparation and the
// report writer. All stay on the service-internal registry and never enter the
// MCP surface (ADR-0079, ADR-0098).
func (s *Service) registerSkillWorkspaceTools(reg *aitools.Registry) {
	reg.Register(
		"skill_prepare_plan",
		"Run an imported skill's read-only scripts/branch_plan.py against a branch workbook and create a PENDING approval card. "+
			"It never fetches, checks out or reviews anything and never approves the card itself: show the returned plan to the user and ask them to confirm the card in Settings → Skills. "+
			"Until that card is approved, only scripts/branch_plan.py may run.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":      map[string]any{"type": "string", "description": "Skill package name"},
				"workbook":  map[string]any{"type": "string", "description": "Absolute path to the branch workbook (.xlsx)"},
				"workspace": map[string]any{"type": "string", "description": "Absolute path to the workspace root the workbook's repo paths are relative to"},
				"project":   map[string]any{"type": "string", "description": "Project name from the workbook"},
			},
			"required": []string{"name", "workbook", "workspace", "project"},
		},
		func(ctx context.Context, args map[string]any) (any, error) {
			rec, err := s.SkillPreparePlan(ctx, argText(args, "name"), argText(args, "workbook"), argText(args, "workspace"), argText(args, "project"))
			if err != nil {
				return nil, err
			}
			var plan map[string]any
			_ = json.Unmarshal([]byte(rec.PlanJSON), &plan)
			return skillPlanToolResult{PlanID: rec.ID, Status: rec.Status, Skill: rec.Skill, Plan: plan}, nil
		},
	)

	reg.Register(
		"skill_write_file",
		"Write (or append to) a text file in this skill's workspace (<dataDir>/skill-workspaces/<skill>/). "+
			"USE THIS to compress long material: save condensed working notes, structured findings or drafts to files (e.g. notes.md, findings.json, coverage.csv) instead of putting raw output in the chat reply, then summarize and link the files. "+
			"Allowed extensions: .md .json .csv .html .txt .log .yaml. Limits: 256 KiB per file, 8 MiB per workspace. Paths are relative to the skill workspace and cannot escape it.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":    map[string]any{"type": "string", "description": "Skill package name"},
				"path":    map[string]any{"type": "string", "description": "File path relative to the skill workspace, e.g. 'notes.md' or 'review/findings-draft.json'"},
				"content": map[string]any{"type": "string", "description": "Text content to write"},
				"append":  map[string]any{"type": "boolean", "description": "Append instead of overwriting (default false)"},
			},
			"required": []string{"name", "path", "content"},
		},
		func(_ context.Context, args map[string]any) (any, error) {
			name := argText(args, "name")
			rel, _ := args["path"].(string)
			content, _ := args["content"].(string)
			appendMode, _ := args["append"].(bool)
			return s.SkillWorkspaceWrite(name, rel, content, appendMode)
		},
	)

	reg.Register(
		"skill_read_workspace_file",
		"Read a line window of one file previously written to this skill's workspace (default first 400 lines; pass offset/limit to page). "+
			"Use it to recall condensed notes or drafts across rounds and turns without re-running searches.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":   map[string]any{"type": "string", "description": "Skill package name"},
				"path":   map[string]any{"type": "string", "description": "File path relative to the skill workspace"},
				"offset": map[string]any{"type": "number", "description": "1-based first line to return (default 1)"},
				"limit":  map[string]any{"type": "number", "description": "Number of lines to return (default 400, max 2000)"},
			},
			"required": []string{"name", "path"},
		},
		func(_ context.Context, args map[string]any) (any, error) {
			name := argText(args, "name")
			rel, _ := args["path"].(string)
			return s.SkillWorkspaceRead(name, rel, argInt(args, "offset"), argInt(args, "limit"))
		},
	)

	reg.Register(
		"skill_list_workspace_files",
		"List the files currently stored in this skill's workspace with their sizes.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{"type": "string", "description": "Skill package name"},
			},
			"required": []string{"name"},
		},
		func(_ context.Context, args map[string]any) (any, error) {
			return s.SkillWorkspaceList(argText(args, "name"))
		},
	)

	reg.Register(
		"skill_write_report",
		"Generate the four whitelisted review report files (index.html, findings.json, coverage.csv, manifest.json) for an imported skill. "+
			"Requires the latest plan card for this skill to be APPROVED by the user in Settings → Skills. "+
			"findings is a JSON object whose `findings` array holds the confirmed issues (severity, title, location, evidence, impact, fix); sensitive values are redacted server-side and manifest.json is derived from the approved card, never hand-written. "+
			"Returns the report directory and file list — link those in the final answer instead of pasting the full report.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{"type": "string", "description": "Skill package name"},
				"findings": map[string]any{
					"type":        "object",
					"description": "Findings object; must contain a `findings` array. Each item: severity, title, location, evidence, impact, fix.",
				},
				"coverage_csv": map[string]any{"type": "string", "description": "Optional CSV coverage table (header + rows); ignored when per-repo progress rows exist"},
				"repo_facts": map[string]any{
					"type":        "object",
					"description": "Optional per-repo facts keyed by repo path: origin_url, commit_sha, commit_time, pull_result, workspace_status, patch_sha256, review_path",
				},
				"plan_id": map[string]any{"type": "number", "description": "Optional approved plan card id; defaults to the latest approved card for this skill"},
			},
			"required": []string{"name", "findings"},
		},
		func(_ context.Context, args map[string]any) (any, error) {
			name := argText(args, "name")
			rawFindings, ok := args["findings"]
			if !ok || rawFindings == nil {
				return nil, fmt.Errorf("findings is required")
			}
			var findingsJSON string
			if s, isStr := rawFindings.(string); isStr {
				findingsJSON = s
			} else {
				b, err := json.Marshal(rawFindings)
				if err != nil {
					return nil, fmt.Errorf("findings must be a JSON object: %w", err)
				}
				findingsJSON = string(b)
			}
			coverage, _ := args["coverage_csv"].(string)
			repoFacts := ""
			if raw, ok := args["repo_facts"]; ok && raw != nil {
				if s, isStr := raw.(string); isStr {
					repoFacts = s
				} else {
					b, err := json.Marshal(raw)
					if err != nil {
						return nil, fmt.Errorf("repo_facts must be a JSON object: %w", err)
					}
					repoFacts = string(b)
				}
			}
			planID := int64(argInt(args, "plan_id"))
			if planID <= 0 {
				latest, err := s.latestApprovedSkillPlan(name)
				if err != nil {
					return nil, err
				}
				planID = latest
			} else {
				rec, err := db.GetSkillPlan(s.db, planID)
				if err != nil {
					return nil, err
				}
				if rec.Skill != name {
					return nil, fmt.Errorf("plan %d belongs to skill %q, not %q", planID, rec.Skill, name)
				}
			}
			res, err := s.SkillWriteReport(planID, findingsJSON, coverage, repoFacts)
			if err != nil {
				return nil, err
			}
			return skillReportToolResult{Skill: name, Dir: res.Dir, Files: res.Files, Manifest: res.Manifest}, nil
		},
	)
}
