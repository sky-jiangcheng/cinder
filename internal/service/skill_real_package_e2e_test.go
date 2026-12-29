package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// realBranchPlanScript loads the real codex-security-review branch_plan.py
// snapshot from testdata. P4 regression (ADR-0099) drives the real script
// through the generic service skeleton instead of a hand-written stub, so the
// gate entry, plan snapshot, approval card, progress items and report write
// are exercised against the real package's output contract.
func loadRealBranchPlanScript(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/codex-security-review/scripts/branch_plan.py")
	if err != nil {
		t.Fatalf("read real script snapshot: %v", err)
	}
	return string(data)
}

// realPackageMDNoManifest mirrors the real downloaded package: its SKILL.md
// carries only name/description, no `cinder` capability declaration.
const realPackageMDNoManifest = `---
name: codex-security-review
description: 对本地项目进行可追溯的前后端安全与业务逻辑审查，核对项目分支清单，等待用户确认更新方式后执行。
---

# 项目安全 Review v2

Read [scripts/branch_plan.py](scripts/branch_plan.py) before any review.
`

// realPackageManifestCinder is the ADR-0099 declaration the real package would
// carry once its manifest is filled in: gate entry, inputs, plan fields,
// progress stages and report allowlist all declared, not hardcoded.
const realPackageManifestCinder = `{"gate":{"entry_script":"scripts/branch_plan.py","inputs":[{"key":"workbook","label":"分支清单工作簿","type":"file","required":true},{"key":"workspace","label":"本地工作区根目录","type":"dir","required":true},{"key":"project","label":"项目名","type":"text","required":true}],"plan_fields":["status","network_accessed","repositories"]},"external":"git","progress":{"item_label":"仓库","stages":["pending","in_progress","reviewed","blocked"]},"report":{"files":["index.html","findings.json","coverage.csv","manifest.json"]}}`

func importRealPackage(t *testing.T, svc *Service, skillMD string) {
	t.Helper()
	zipPath := makeSkillZip(t, map[string]string{
		"codex-security-review/SKILL.md":             skillMD,
		"codex-security-review/scripts/branch_plan.py": loadRealBranchPlanScript(t),
		"codex-security-review/scripts/other.py":      "print('other')\n",
	})
	if _, err := svc.ImportSkillZip(zipPath); err != nil {
		t.Fatalf("ImportSkillZip: %v", err)
	}
	if err := svc.ToggleSkillScripts("codex-security-review", true); err != nil {
		t.Fatalf("ToggleSkillScripts: %v", err)
	}
}

// prepareRealWorkspace lays out the local git tree the real planner expects:
// <workspace>/pay/pay-cbipay-third-api/.git, so git_exists resolves true.
func prepareRealWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	repo := filepath.Join(ws, "pay", "pay-cbipay-third-api", ".git")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	return ws
}

// TestRealPackageDegradesSafelyWithoutManifest is the current real package: no
// `cinder` declaration, so the generic skeleton must degrade to "no gate", not
// fall back to the old hardcoded branch_plan.py filename. The entry script is
// still runnable once scripts are opted in, with its real output contract.
func TestRealPackageDegradesSafelyWithoutManifest(t *testing.T) {
	svc, _ := setupService(t)
	svc.skillsDir = t.TempDir()
	svc.reportsDir = t.TempDir()
	importRealPackage(t, svc, realPackageMDNoManifest)

	manifest, err := svc.skillManifest("codex-security-review")
	if err != nil {
		t.Fatalf("skillManifest: %v", err)
	}
	if manifest.HasGate() || manifest.EntryScript() != "" {
		t.Fatalf("undeclared package must have no gate, got entry %q", manifest.EntryScript())
	}
	wantDefaults := map[string]bool{"index.html": true, "findings.json": true, "coverage.csv": true, "manifest.json": true}
	if len(manifest.ReportFiles()) != len(wantDefaults) {
		t.Fatalf("default report files = %v", manifest.ReportFiles())
	}
	for _, f := range manifest.ReportFiles() {
		if !wantDefaults[f] {
			t.Fatalf("unexpected default report file %q", f)
		}
	}
	if stages := strings.Join(manifest.Stages(), ","); stages != "pending,in_progress,reviewed,blocked" {
		t.Fatalf("default stages = %q", stages)
	}

	// Without a gate, PrepareSkillApproval refuses rather than inventing one.
	if _, err := svc.PrepareSkillApproval(context.Background(), "codex-security-review", nil); err == nil {
		t.Fatal("undeclared package must not synthesize an approval gate")
	} else if !strings.Contains(err.Error(), "does not declare an approval gate") {
		t.Fatalf("unexpected Prepare error: %v", err)
	}

	// The real planner still runs through the generic script channel.
	workbook := minimalPlanXLSX(t, "feature-cbipay-3.0.6-customer-20260910", "master")
	ws := prepareRealWorkspace(t)
	res, err := svc.SkillRunScript(context.Background(), "codex-security-review", "scripts/branch_plan.py",
		[]string{"--workbook", workbook, "--workspace", ws, "--project", "pay"}, "test")
	if err != nil {
		t.Fatalf("SkillRunScript: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("real planner exited %d: %s", res.ExitCode, res.Stderr)
	}
	var plan map[string]any
	if err := json.Unmarshal([]byte(res.Stdout), &plan); err != nil {
		t.Fatalf("plan output is not JSON: %v\n%s", err, res.Stdout)
	}
	if plan["status"] != "awaiting_user_confirmation" {
		t.Fatalf("status = %v", plan["status"])
	}
	if net, _ := plan["network_accessed"].(bool); net {
		t.Fatal("planner must not report network access")
	}
	repos, _ := plan["repositories"].([]any)
	if len(repos) != 1 {
		t.Fatalf("repositories = %d, want 1", len(repos))
	}
	repo, _ := repos[0].(map[string]any)
	if repo["target_branch"] == "" || repo["listed_actual_branch"] == "" {
		t.Fatalf("repo row missing branch facts: %+v", repo)
	}
}

// TestRealPackageFullGateFlowWithDeclaredManifest runs the real planner end to
// end through the generic approval state machine: prepare → pending gate lock →
// human approval → progress item → report write. The declaration drives every
// entry, input, plan-field and report allowlist; no sample key is hardcoded in
// the service call.
func TestRealPackageFullGateFlowWithDeclaredManifest(t *testing.T) {
	svc, _ := setupService(t)
	svc.skillsDir = t.TempDir()
	svc.reportsDir = t.TempDir()
	importRealPackage(t, svc, "---\nname: codex-security-review\ndescription: review\ncinder: '"+realPackageManifestCinder+"'\n---\n# Review\n")

	workbook := minimalPlanXLSX(t, "feature-cbipay-3.0.6-customer-20260910", "master")
	ws := prepareRealWorkspace(t)

	// Before approval, only the declared entry script may run.
	if _, err := svc.SkillRunScript(context.Background(), "codex-security-review", "scripts/other.py", nil, "test"); err == nil {
		t.Fatal("other.py must be blocked before approval")
	}

	card, err := svc.PrepareSkillApproval(context.Background(), "codex-security-review", map[string]string{
		"workbook": workbook, "workspace": ws, "project": "pay",
	})
	if err != nil {
		t.Fatalf("PrepareSkillApproval: %v", err)
	}
	if card.Status != "pending" || len(card.PlanSHA256) != 64 {
		t.Fatalf("unexpected pending card: %+v", card)
	}
	if _, err := svc.SkillRunScript(context.Background(), "codex-security-review", "scripts/other.py", nil, "test"); err == nil {
		t.Fatal("other.py must stay locked while the card is pending")
	}

	approved, err := svc.ConfirmSkillApproval(card.ID, map[string]any{
		"approved":        true,
		"pull_latest":    true,
		"save_mode":      "independent snapshot",
		"summary":        "确认按清单分支拉取后审查",
		"ack_differences": true,
		"branches":       map[string]any{`pay\pay-cbipay-third-api`: "feature-cbipay-3.0.6-customer-20260910"},
	})
	if err != nil {
		t.Fatalf("ConfirmSkillApproval: %v", err)
	}
	if approved.Status != "approved" {
		t.Fatalf("status = %s", approved.Status)
	}
	if _, err := svc.SkillRunScript(context.Background(), "codex-security-review", "scripts/other.py", nil, "test"); err != nil {
		t.Fatalf("other.py should unlock after approval: %v", err)
	}

	// Progress item key comes from the real plan snapshot's repositories[].repo.
	var planData map[string]any
	if err := json.Unmarshal([]byte(card.PlanJSON), &planData); err != nil {
		t.Fatalf("plan JSON: %v", err)
	}
	repos, _ := planData["repositories"].([]any)
	if len(repos) != 1 {
		t.Fatalf("repositories = %d", len(repos))
	}
	repoRow, _ := repos[0].(map[string]any)
	itemKey, _ := repoRow["repo"].(string)
	if itemKey == "" {
		t.Fatal("repo item key is empty")
	}
	items, err := svc.SetSkillApprovalItem(approved.ID, itemKey, "reviewed", "9f3c2a1b4d5e", "已完成鉴权与越权链路核查")
	if err != nil {
		t.Fatalf("SetSkillApprovalItem: %v", err)
	}
	if len(items) != 1 || items[0].Status != "reviewed" {
		t.Fatalf("items = %+v", items)
	}

	findings := `{"findings":[{"severity":"high","title":"Auth bypass","location":"Api.java:42","evidence":"Bearer abcdefgh12345678 token=supersecret","impact":"越权","fix":"校验身份"}]}`
	res, err := svc.SkillWriteReport(approved.ID, findings, "", "")
	if err != nil {
		t.Fatalf("SkillWriteReport: %v", err)
	}
	wantFiles := []string{"coverage.csv", "findings.json", "index.html", "manifest.json"}
	if strings.Join(res.Files, ",") != strings.Join(wantFiles, ",") {
		t.Fatalf("files = %v", res.Files)
	}

	manifestBody, err := os.ReadFile(res.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(manifestBody, &manifest); err != nil {
		t.Fatalf("manifest JSON: %v", err)
	}
	approvalID, _ := manifest["approval_id"].(float64)
	if int64(approvalID) != approved.ID {
		t.Fatalf("manifest approval_id = %v, want %d", approvalID, approved.ID)
	}
	snapshot, _ := manifest["plan_snapshot"].(map[string]any)
	if snapshot == nil {
		t.Fatal("manifest must retain the plan snapshot")
	}
	if len(skillGetString(manifest, "plan_sha256")) != 64 {
		t.Fatal("manifest plan_sha256 missing")
	}
	// Secrets are redacted from the findings machine file.
	findingsBody, err := os.ReadFile(filepath.Join(res.Dir, "findings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(findingsBody), "supersecret") || strings.Contains(string(findingsBody), "abcdefgh12345678") {
		t.Fatal("secrets leaked into findings.json")
	}
}
