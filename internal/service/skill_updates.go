package service

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strings"

	"repotory/internal/db"
)

const skillGitUpdatesConfigKey = "skill_git_updates"

var skillReviewStatuses = map[string]bool{
	"pending": true, "in_progress": true, "reviewed": true, "blocked": true,
}

// SkillGitUpdatesEnabled reports the global default-off opt-in for controlled
// git Fetch/Checkout (S3 #11). Absent or anything other than "1" means OFF.
func (s *Service) SkillGitUpdatesEnabled() bool {
	v, err := db.GetConfig(s.db, skillGitUpdatesConfigKey)
	return err == nil && v == "1"
}

// SetSkillGitUpdatesEnabled flips the global opt-in. It never fetches or checks
// out anything by itself.
func (s *Service) SetSkillGitUpdatesEnabled(enabled bool) error {
	v := "0"
	if enabled {
		v = "1"
	}
	return s.UpdateConfig(skillGitUpdatesConfigKey, v)
}

// approvedPlanRepo resolves one repository and its human-approved branch from
// one approved approval card. The plan's decision is the only source of the
// approved branch; plan data is the only source of local_path and git_exists.
func approvedPlanRepo(plan db.SkillPlanRecord, repo string) (localPath, branch string, err error) {
	if plan.Status != "approved" {
		return "", "", fmt.Errorf("skill plan %d is not approved", plan.ID)
	}
	var planData, decision map[string]any
	if err := json.Unmarshal([]byte(plan.PlanJSON), &planData); err != nil {
		return "", "", err
	}
	if err := json.Unmarshal([]byte(plan.DecisionJSON), &decision); err != nil {
		return "", "", err
	}
	branches, _ := decision["branches"].(map[string]any)
	branch = strings.TrimSpace(skillGetString(branches, repo))
	if branch == "" {
		return "", "", fmt.Errorf("no approved branch for %s in skill plan %d", repo, plan.ID)
	}
	for _, raw := range planData["repositories"].([]any) {
		row, _ := raw.(map[string]any)
		if skillGetString(row, "repo") != repo {
			continue
		}
		localPath = skillGetString(row, "local_path")
		if localPath == "" {
			return "", "", fmt.Errorf("no local_path for %s in skill plan %d", repo, plan.ID)
		}
		if exists, _ := row["git_exists"].(bool); !exists {
			return "", "", fmt.Errorf("%s has no local git repository", repo)
		}
		return localPath, branch, nil
	}
	return "", "", fmt.Errorf("repository %s is not in skill plan %d", repo, plan.ID)
}

// SkillControlledUpdate runs one human-gated Fetch or Checkout for a single
// repository of an approved plan. Disabled by default; on any failure the
// repository is marked "blocked" and audited, never rolled back to master/main.
func (s *Service) SkillControlledUpdate(ctx context.Context, planID int64, repo, action string) (db.SkillGitUpdateRecord, error) {
	action = strings.TrimSpace(action)
	if action != "fetch" && action != "checkout" {
		return db.SkillGitUpdateRecord{}, fmt.Errorf("action must be fetch or checkout")
	}
	record := db.SkillGitUpdateRecord{PlanID: planID, Repo: repo, Action: action, Status: "blocked"}
	fail := func(err error) (db.SkillGitUpdateRecord, error) {
		record.Detail = err.Error()
		_ = db.InsertSkillGitUpdate(s.db, record)
		_ = db.UpsertSkillRepoProgress(s.db, db.SkillRepoProgress{
			PlanID: planID, Repo: repo, UpdateStatus: "blocked", UpdateDetail: record.Detail,
		})
		return record, err
	}
	if !s.SkillGitUpdatesEnabled() {
		return fail(fmt.Errorf("controlled git updates are disabled; enable them in Settings first"))
	}
	plan, err := db.GetSkillPlan(s.db, planID)
	if err != nil {
		return fail(err)
	}
	localPath, branch, err := approvedPlanRepo(plan, repo)
	if err != nil {
		return fail(err)
	}
	record.Branch = branch
	var runErr error
	if action == "fetch" {
		runErr = s.git.ControlledFetch(ctx, localPath, branch)
	} else {
		runErr = s.git.ControlledCheckout(ctx, localPath, branch)
	}
	if runErr != nil {
		return fail(runErr)
	}
	detail := action + " " + branch
	record.Status = "ok"
	record.Detail = detail
	if err := db.InsertSkillGitUpdate(s.db, record); err != nil {
		return record, err
	}
	if err := db.UpsertSkillRepoProgress(s.db, db.SkillRepoProgress{
		PlanID: planID, Repo: repo, UpdateStatus: "ok", UpdateDetail: detail,
	}); err != nil {
		return record, err
	}
	return record, nil
}

// SkillListGitUpdates returns the controlled git audit trail for one plan.
func (s *Service) SkillListGitUpdates(planID int64, limit int) ([]db.SkillGitUpdateRecord, error) {
	return db.ListSkillGitUpdates(s.db, planID, limit)
}

// SkillListProgress returns one row per repository of an approved plan in plan
// order, filling in "pending" defaults for repositories not yet touched. This
// single result drives the coverage matrix, coverage.csv and resume.
func (s *Service) SkillListProgress(planID int64) ([]db.SkillRepoProgress, error) {
	plan, err := db.GetSkillPlan(s.db, planID)
	if err != nil {
		return nil, err
	}
	if plan.Status != "approved" {
		return nil, fmt.Errorf("skill plan %d is not approved", planID)
	}
	var planData map[string]any
	if err := json.Unmarshal([]byte(plan.PlanJSON), &planData); err != nil {
		return nil, err
	}
	stored, err := db.ListSkillRepoProgress(s.db, planID)
	if err != nil {
		return nil, err
	}
	byRepo := map[string]db.SkillRepoProgress{}
	for _, r := range stored {
		byRepo[r.Repo] = r
	}
	rows, ok := planData["repositories"].([]any)
	if !ok {
		return nil, fmt.Errorf("skill plan %d has no repositories", planID)
	}
	out := make([]db.SkillRepoProgress, 0, len(rows))
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		name := skillGetString(row, "repo")
		if p, ok := byRepo[name]; ok {
			out = append(out, p)
			continue
		}
		out = append(out, db.SkillRepoProgress{
			PlanID: planID, Repo: name, UpdateStatus: "not_started",
			ReviewStatus: "pending",
		})
	}
	return out, nil
}

// SkillSetProgress records one repository's review state (S3 #12). Only an
// approved plan can carry progress, and every repo must belong to that plan.
func (s *Service) SkillSetProgress(planID int64, repo, reviewStatus, commitSHA, note string) ([]db.SkillRepoProgress, error) {
	reviewStatus = strings.TrimSpace(reviewStatus)
	if !skillReviewStatuses[reviewStatus] {
		return nil, fmt.Errorf("invalid review status %q", reviewStatus)
	}
	rows, err := s.SkillListProgress(planID)
	if err != nil {
		return nil, err
	}
	found := false
	for _, r := range rows {
		if r.Repo == repo {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("repository %s is not in skill plan %d", repo, planID)
	}
	progress := db.SkillRepoProgress{
		PlanID: planID, Repo: repo, ReviewStatus: reviewStatus,
		CommitSHA: strings.TrimSpace(commitSHA), Note: strings.TrimSpace(note),
	}
	if err := db.UpsertSkillRepoProgress(s.db, progress); err != nil {
		return nil, err
	}
	return s.SkillListProgress(planID)
}

// SkillResumePlan summarises interrupted work from the persisted progress rows
// (S3 #12). No git or source operation is performed: the caller decides what to
// run next from the remaining repositories and their approved branches.
func (s *Service) SkillResumePlan(planID int64) (map[string]any, error) {
	rows, err := s.SkillListProgress(planID)
	if err != nil {
		return nil, err
	}
	plan, err := db.GetSkillPlan(s.db, planID)
	if err != nil {
		return nil, err
	}
	var decision map[string]any
	if err := json.Unmarshal([]byte(plan.DecisionJSON), &decision); err != nil {
		return nil, err
	}
	branches, _ := decision["branches"].(map[string]any)
	remaining := []map[string]any{}
	blocked := []string{}
	reviewed := 0
	for _, r := range rows {
		if r.ReviewStatus == "reviewed" {
			reviewed++
			continue
		}
		remaining = append(remaining, map[string]any{
			"repo": r.Repo, "approved_branch": skillGetString(branches, r.Repo),
			"update_status": r.UpdateStatus, "review_status": r.ReviewStatus,
			"note": r.Note,
		})
		if r.ReviewStatus == "blocked" || r.UpdateStatus == "blocked" {
			blocked = append(blocked, r.Repo)
		}
	}
	return map[string]any{
		"plan_id": planID, "total": len(rows), "reviewed": reviewed,
		"remaining": remaining, "blocked": blocked,
	}, nil
}

// skillCoverageCSV derives coverage.csv from the persisted progress rows.
// CSV cells are escaped (and formulas neutralised) before writing.
func (s *Service) skillCoverageCSV(planID int64, rows []db.SkillRepoProgress) (string, error) {
	plan, err := db.GetSkillPlan(s.db, planID)
	if err != nil {
		return "", err
	}
	var decision map[string]any
	if err := json.Unmarshal([]byte(plan.DecisionJSON), &decision); err != nil {
		return "", err
	}
	branches, _ := decision["branches"].(map[string]any)
	var b strings.Builder
	w := csv.NewWriter(&b)
	safe := func(v string) string {
		v = strings.TrimSpace(v)
		if strings.HasPrefix(v, "=") || strings.HasPrefix(v, "+") || strings.HasPrefix(v, "-") || strings.HasPrefix(v, "@") {
			return "'" + v
		}
		return v
	}
	if err := w.Write([]string{"repo", "approved_branch", "review_status", "update_status", "commit_sha", "note"}); err != nil {
		return "", err
	}
	for _, r := range rows {
		if err := w.Write([]string{
			safe(r.Repo), safe(skillGetString(branches, r.Repo)), safe(r.ReviewStatus),
			safe(r.UpdateStatus), safe(r.CommitSHA), safe(r.Note),
		}); err != nil {
			return "", err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", err
	}
	return b.String(), nil
}
