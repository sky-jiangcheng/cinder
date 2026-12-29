package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupWorkspaceSkill(t *testing.T) *Service {
	t.Helper()
	svc, _ := setupService(t)
	svc.skillsDir = t.TempDir()
	svc.workspacesDir = t.TempDir()
	if _, err := svc.ImportSkillZip(makeSkillZip(t, sampleSkillFiles())); err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestSkillWorkspaceWriteReadListAndConfinement(t *testing.T) {
	svc := setupWorkspaceSkill(t)

	file, err := svc.SkillWorkspaceWrite("demo-skill", "notes.md", "line1\nline2\nline3", false)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if file.Path != "notes.md" || file.Bytes != len("line1\nline2\nline3") || !strings.HasSuffix(file.Workspace, "demo-skill") {
		t.Fatalf("unexpected write result: %+v", file)
	}
	if _, err := svc.SkillWorkspaceWrite("demo-skill", "notes.md", "\nline4", true); err != nil {
		t.Fatalf("append: %v", err)
	}
	got, err := svc.SkillWorkspaceRead("demo-skill", "notes.md", 2, 2)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got.Content != "line2\nline3" || got.StartLine != 2 || got.TotalLines != 4 || !got.Truncated {
		t.Fatalf("unexpected window: %+v", got)
	}
	// A nested path creates its parent directories inside the workspace.
	if _, err := svc.SkillWorkspaceWrite("demo-skill", "review/findings-draft.json", `{"findings":[]}`, false); err != nil {
		t.Fatalf("nested write: %v", err)
	}
	list, err := svc.SkillWorkspaceList("demo-skill")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	paths := map[string]bool{}
	for _, f := range list.Files {
		paths[f.Path] = true
	}
	if !paths["notes.md"] || !paths["review/findings-draft.json"] {
		t.Fatalf("workspace list missing files: %+v", list.Files)
	}

	// Escapes, scripts and over-deep paths are rejected before touching disk.
	for _, bad := range []string{"../escape.md", "/etc/passwd.md", "scripts/x.py", "a/b/c/d/e.md", "dir\\..\\evil.md", "C:evil.md", "notes.exe", ""} {
		if _, err := svc.SkillWorkspaceWrite("demo-skill", bad, "x", false); err == nil {
			t.Errorf("path %q should have been rejected", bad)
		}
	}
	// Oversized content is refused.
	if _, err := svc.SkillWorkspaceWrite("demo-skill", "big.txt", strings.Repeat("a", skillWorkspaceMaxFileBytes+1), false); err == nil {
		t.Fatal("content over the per-file cap must be rejected")
	}

	// Disabled skill blocks workspace access; existing files stay on disk.
	if err := svc.ToggleSkill("demo-skill", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SkillWorkspaceWrite("demo-skill", "notes.md", "x", false); err == nil {
		t.Fatal("disabled skill must not allow workspace writes")
	}
	if _, err := svc.SkillWorkspaceRead("demo-skill", "notes.md", 0, 0); err == nil {
		t.Fatal("disabled skill must not allow workspace reads")
	}
}

func TestSkillWorkspaceQuota(t *testing.T) {
	svc := setupWorkspaceSkill(t)
	chunk := strings.Repeat("a", skillWorkspaceMaxFileBytes)
	// 32 × 256 KiB fills the 8 MiB workspace budget exactly.
	for i := 0; i < 32; i++ {
		name := "blob-" + string(rune('a'+i/26)) + string(rune('a'+i%26)) + ".txt"
		if _, err := svc.SkillWorkspaceWrite("demo-skill", name, chunk, false); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}
	if _, err := svc.SkillWorkspaceWrite("demo-skill", "one-more.txt", "x", false); err == nil {
		t.Fatal("workspace over the 8 MiB budget must be rejected")
	}
	// Overwriting an existing file does not count the old bytes twice.
	if _, err := svc.SkillWorkspaceWrite("demo-skill", "blob-aa.txt", "small", false); err != nil {
		t.Fatalf("overwrite should fit after freeing bytes: %v", err)
	}
}

func TestSkillWorkspaceToolsAndArtifacts(t *testing.T) {
	svc := setupWorkspaceSkill(t)
	ctx := context.Background()
	rec := newRecordingCaller(svc.toolRegistry)

	mustCall := func(name string, args map[string]any) any {
		t.Helper()
		raw, _ := json.Marshal(args)
		res, err := rec.Call(ctx, name, string(raw))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res
	}

	res := mustCall("skill_write_file", map[string]any{"name": "demo-skill", "path": "notes.md", "content": "condensed notes"})
	wf, ok := res.(SkillWorkspaceFile)
	if !ok || wf.Path != "notes.md" {
		t.Fatalf("unexpected skill_write_file result: %#v", res)
	}
	if len(rec.artifacts) != 1 || rec.artifacts[0].Kind != "file" || rec.artifacts[0].Path != "notes.md" {
		t.Fatalf("artifacts after write: %+v", rec.artifacts)
	}

	read := mustCall("skill_read_workspace_file", map[string]any{"name": "demo-skill", "path": "notes.md"})
	rc, ok := read.(SkillWorkspaceContent)
	if !ok || rc.Content != "condensed notes" {
		t.Fatalf("unexpected skill_read_workspace_file result: %#v", read)
	}
	listed := mustCall("skill_list_workspace_files", map[string]any{"name": "demo-skill"})
	if ll, ok := listed.(SkillWorkspaceList); !ok || len(ll.Files) != 1 {
		t.Fatalf("unexpected skill_list_workspace_files result: %#v", listed)
	}

	// skill_read_file supports a line window for long references.
	windowAny, err := svc.toolRegistry.Call(ctx, "skill_read_file", `{"name":"demo-skill","path":"SKILL.md","offset":2,"limit":2}`)
	if err != nil {
		t.Fatalf("windowed skill_read_file: %v", err)
	}
	window := windowAny.(map[string]any)
	if window["start_line"] != 2 || !strings.Contains(window["content"].(string), "description:") {
		t.Fatalf("unexpected windowed skill_read_file: %#v", window)
	}

	// The selected-skill prompt tells the model how to compress and write files.
	messages := svc.evidenceMessagesWithPrefetch(ctx, 0, "q", "", nil, "", "demo-skill")
	system := messages[0].Content
	for _, want := range []string{"skill_write_file", "skill_write_report", "skill_prepare_plan", "skill workspace"} {
		if !strings.Contains(system, want) {
			t.Errorf("system prompt is missing %q", want)
		}
	}
}

func TestSkillPlanAndReportChatTools(t *testing.T) {
	svc, workspace := setupPlanSkill(t)
	svc.workspacesDir = t.TempDir()
	ctx := context.Background()
	rec := newRecordingCaller(svc.toolRegistry)

	call := func(name string, args map[string]any) (any, error) {
		raw, _ := json.Marshal(args)
		return rec.Call(ctx, name, string(raw))
	}

	workbook := minimalPlanXLSX(t, "feature-cbipay-3.0.6-customer-20260910", "master")
	planAny, err := call("skill_prepare_plan", map[string]any{
		"name": "codex-security-review",
		"inputs": map[string]any{"workbook": workbook, "workspace": workspace, "project": "pay"},
	})
	if err != nil {
		t.Fatalf("skill_prepare_plan: %v", err)
	}
	planRes, ok := planAny.(skillApprovalToolResult)
	if !ok || planRes.ApprovalID == 0 || planRes.Status != "pending" {
		t.Fatalf("unexpected prepare result: %#v", planAny)
	}
	if repos, _ := planRes.Plan["repositories"].([]any); len(repos) != 1 {
		t.Fatalf("plan payload missing repositories: %#v", planRes.Plan)
	}

	// Unapproved card: the report tool refuses and says who must confirm.
	if _, err := call("skill_write_report", map[string]any{
		"name":     "codex-security-review",
		"findings": map[string]any{"findings": []any{}},
	}); err == nil || !strings.Contains(err.Error(), "confirm") {
		t.Fatalf("report before approval should fail with a confirmation hint, got %v", err)
	}

	branch := "feature-cbipay-3.0.6-customer-20260910"
	if _, err := svc.ConfirmSkillApproval(planRes.ApprovalID, map[string]any{
		"approved": true, "pull_latest": false, "save_mode": "local",
		"summary": "确认按清单分支审查", "ack_differences": true,
		"branches": map[string]any{`pay\pay-cbipay-third-api`: branch},
	}); err != nil {
		t.Fatalf("ConfirmSkillApproval: %v", err)
	}

	reportAny, err := call("skill_write_report", map[string]any{
		"name": "codex-security-review",
		"findings": map[string]any{"findings": []any{map[string]any{
			"severity": "high", "title": "Auth bypass", "location": "Api.java:42",
			"evidence": "Bearer abcdefgh12345678", "impact": "越权", "fix": "校验身份",
		}}},
		"coverage_csv": "repo,state\npay,checked\n",
	})
	if err != nil {
		t.Fatalf("skill_write_report: %v", err)
	}
	rep, ok := reportAny.(skillReportToolResult)
	if !ok || len(rep.Files) != 4 {
		t.Fatalf("unexpected report result: %#v", reportAny)
	}
	for _, f := range []string{"index.html", "findings.json", "coverage.csv", "manifest.json"} {
		if _, err := os.Stat(filepath.Join(rep.Dir, f)); err != nil {
			t.Fatalf("report file %s missing: %v", f, err)
		}
	}
	if len(rec.artifacts) != 1 || rec.artifacts[0].Kind != "report" || rec.artifacts[0].Dir != rep.Dir {
		t.Fatalf("artifacts after report: %+v", rec.artifacts)
	}
	rawFindings, err := os.ReadFile(filepath.Join(rep.Dir, "findings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawFindings), "abcdefgh12345678") {
		t.Fatal("findings.json must redact bearer tokens")
	}
}
