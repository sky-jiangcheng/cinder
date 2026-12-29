package service

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"repotory/internal/core/git"
	"repotory/internal/db"
)

const approvedTestBranch = "feature-cbipay-3.0.6-customer-20260910"

func gitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=tester", "GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=tester", "GIT_COMMITTER_EMAIL=tester@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// setupApprovedPlanWithRepo prepares an approved card plus a real git clone at
// the local_path emitted by stubBranchPlanScript.
func setupApprovedPlanWithRepo(t *testing.T) (*Service, int64, string, string) {
	t.Helper()
	svc, workspace := setupPlanSkill(t)
	// Replace the fake git provider with the real local one for controlled updates.
	svc.git = git.NewLocalGitProvider()

	// Create the local git repo before prepare so branch_plan.py reports git_exists=true.
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o750); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, root, "init", "-q", "--bare", "-b", "main", origin)
	gitCmd(t, seed, "init", "-q", "-b", "main")
	gitCmd(t, seed, "config", "user.name", "tester")
	gitCmd(t, seed, "config", "user.email", "tester@example.com")
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("# demo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, seed, "add", ".")
	gitCmd(t, seed, "commit", "-q", "-m", "init")
	gitCmd(t, seed, "checkout", "-q", "-b", approvedTestBranch)
	if err := os.WriteFile(filepath.Join(seed, "feature.txt"), []byte("appended\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, seed, "add", ".")
	gitCmd(t, seed, "commit", "-q", "-m", "feature")
	gitCmd(t, seed, "remote", "add", "origin", origin)
	gitCmd(t, seed, "push", "-q", "origin", "main", approvedTestBranch)

	target := filepath.Join(workspace, "pay", "pay-cbipay-third-api")
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, filepath.Dir(target), "clone", "-q", origin, target)
	gitCmd(t, target, "config", "user.name", "tester")
	gitCmd(t, target, "config", "user.email", "tester@example.com")

	workbook := minimalPlanXLSX(t, approvedTestBranch, "master")
	plan, err := svc.PrepareSkillApproval(context.Background(), "codex-security-review", map[string]string{
		"workbook": workbook, "workspace": workspace, "project": "pay",
	})
	if err != nil {
		t.Fatal(err)
	}
	repoName := `pay\pay-cbipay-third-api`
	decision := map[string]any{
		"approved": true, "pull_latest": true, "save_mode": "snapshot",
		"summary": "确认按清单分支", "ack_differences": true,
		"branches": map[string]any{repoName: approvedTestBranch},
	}
	approved, err := svc.ConfirmSkillApproval(plan.ID, decision)
	if err != nil {
		t.Fatal(err)
	}
	return svc, approved.ID, repoName, target
}

func TestSkillControlledUpdateDefaultOffAndApprovedBranchOnly(t *testing.T) {
	svc, planID, repoName, target := setupApprovedPlanWithRepo(t)
	ctx := context.Background()

	// Default off: first attempt is blocked and audited.
	if svc.SkillGitUpdatesEnabled() {
		t.Fatal("controlled git updates must be default off")
	}
	if _, err := svc.SkillControlledUpdate(ctx, planID, repoName, "fetch"); err == nil {
		t.Fatal("controlled fetch must be refused while disabled")
	}
	progress, err := svc.SkillListApprovalItems(planID)
	if err != nil || len(progress) != 1 || progress[0].Status != "blocked" {
		t.Fatalf("blocked status not persisted: %+v %v", progress, err)
	}
	audit, err := svc.ListSkillExternalAudits(planID, 10)
	if err != nil || len(audit) != 1 || audit[0].Status != "blocked" {
		t.Fatalf("blocked audit missing: %+v %v", audit, err)
	}

	if err := svc.SetSkillGitUpdatesEnabled(true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SkillControlledUpdate(ctx, planID, repoName, "fetch"); err != nil {
		t.Fatalf("approved fetch: %v", err)
	}
	if _, err := svc.SkillControlledUpdate(ctx, planID, repoName, "checkout"); err != nil {
		t.Fatalf("approved checkout: %v", err)
	}
	head, err := exec.Command("git", "-C", target, "symbolic-ref", "--short", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(head)) != approvedTestBranch {
		t.Fatalf("HEAD = %q, want %s (%v)", head, approvedTestBranch, err)
	}
	// Only the approved branch is accepted.
	if _, err := svc.SkillControlledUpdate(ctx, planID, repoName, "bogus"); err == nil {
		t.Fatal("invalid action must be refused")
	}
	if _, err := svc.SkillControlledUpdate(ctx, planID, "not-in-plan", "fetch"); err == nil {
		t.Fatal("unlisted item must be refused")
	}
	audit, err = svc.ListSkillExternalAudits(planID, 10)
	if err != nil || len(audit) != 4 || audit[0].Status != "blocked" || audit[1].Status != "ok" || audit[2].Status != "ok" {
		t.Fatalf("audit trail = %+v %v", audit, err)
	}
}

func TestSkillProgressCoverageResumeAndInbox(t *testing.T) {
	svc, planID, repoName, _ := setupApprovedPlanWithRepo(t)

	// Set item review progress and verify coverage derives from it.
	if _, err := svc.SetSkillApprovalItem(planID, repoName, "reviewed", "abc123", "已核对"); err != nil {
		t.Fatalf("SetSkillApprovalItem: %v", err)
	}
	if _, err := svc.SetSkillApprovalItem(planID, repoName, "bogus", "", ""); err == nil {
		t.Fatal("invalid review status must be refused")
	}
	resume, err := svc.ResumeSkillApproval(planID)
	if err != nil || resume["total"] != 1 || resume["reviewed"] != 1 {
		t.Fatalf("resume = %+v %v", resume, err)
	}
	if rows := resume["remaining"].([]map[string]any); len(rows) != 0 {
		t.Fatalf("remaining should be empty: %+v", rows)
	}

	// An approved card with one reviewed item drives coverage.csv.
	plan, err := db.GetSkillApproval(svc.db, planID)
	if err != nil {
		t.Fatal(err)
	}
	report, err := svc.SkillWriteReport(planID, `{"findings":[]}`, "repo,stale\nignored,x\n", "")
	if err != nil {
		t.Fatal(err)
	}
	coverage, err := os.ReadFile(filepath.Join(report.Dir, "coverage.csv"))
	if err != nil || !strings.Contains(string(coverage), repoName) ||
		!strings.Contains(string(coverage), "reviewed") || strings.Contains(string(coverage), "stale") {
		t.Fatalf("coverage.csv must derive from progress items: %q %v", coverage, err)
	}
	html, err := os.ReadFile(filepath.Join(report.Dir, "index.html"))
	if err != nil || !strings.Contains(string(html), "<h2>Progress</h2>") || !strings.Contains(string(html), "已核对") {
		t.Fatalf("HTML progress table missing: %v", err)
	}

	// Report can be filed into the existing inbox todo queue, once only.
	pid := seedProject(t, svc.db, "pay", t.TempDir())
	todo, err := svc.SkillSendReportToInbox(planID, pid)
	if err != nil || todo == nil || !strings.Contains(todo.Title, "Skill 审查报告") {
		t.Fatalf("inbox todo = %+v %v", todo, err)
	}
	dup, err := svc.SkillSendReportToInbox(planID, pid)
	if err != nil || dup != nil {
		t.Fatalf("duplicate inbox filing must be a no-op: %+v %v", dup, err)
	}
	if got := svc.ListTodos(pid); len(got) != 1 {
		t.Fatalf("inbox todos = %d, want 1", len(got))
	}
	_ = plan
}
