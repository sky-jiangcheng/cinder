package db

import (
	"database/sql"
	"fmt"
)

// SkillRepoProgress is the current review/update state of one repository in
// one approved skill plan (S3 #11-#12). It is the single source of truth for
// the coverage matrix, coverage.csv and interruption resume.
type SkillRepoProgress struct {
	PlanID       int64  `json:"plan_id"`
	Repo         string `json:"repo"`
	UpdateStatus string `json:"update_status"`
	UpdateDetail string `json:"update_detail"`
	ReviewStatus string `json:"review_status"`
	CommitSHA    string `json:"commit_sha"`
	Note         string `json:"note"`
	UpdatedAt    string `json:"updated_at"`
}

// SkillGitUpdateRecord is one append-only audit entry for a controlled
// Fetch/Checkout attempt (S3 #11).
type SkillGitUpdateRecord struct {
	ID        int64  `json:"id"`
	PlanID    int64  `json:"plan_id"`
	Repo      string `json:"repo"`
	Branch    string `json:"branch"`
	Action    string `json:"action"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
	CreatedAt string `json:"created_at"`
}

// EnsureSkillPlanRepos upgrades schema to v39: per-repository progress and
// controlled git update audit.
func EnsureSkillPlanRepos(database *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS skill_plan_repos (
			plan_id INTEGER NOT NULL REFERENCES skill_plans(id) ON DELETE CASCADE,
			repo TEXT NOT NULL,
			update_status TEXT NOT NULL DEFAULT 'not_started',
			update_detail TEXT NOT NULL DEFAULT '',
			review_status TEXT NOT NULL DEFAULT 'pending',
			commit_sha TEXT NOT NULL DEFAULT '',
			note TEXT NOT NULL DEFAULT '',
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (plan_id, repo)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_skill_plan_repos_plan ON skill_plan_repos(plan_id, repo)`,
		`CREATE TABLE IF NOT EXISTS skill_git_updates (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			plan_id INTEGER NOT NULL REFERENCES skill_plans(id) ON DELETE CASCADE,
			repo TEXT NOT NULL,
			branch TEXT NOT NULL,
			action TEXT NOT NULL,
			status TEXT NOT NULL,
			detail TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_skill_git_updates_plan ON skill_git_updates(plan_id, id DESC)`,
	}
	for _, stmt := range stmts {
		if _, err := database.Exec(stmt); err != nil {
			return fmt.Errorf("ensure skill plan repos: %w", err)
		}
	}
	return nil
}

// UpsertSkillRepoProgress writes one repository's current state without
// overwriting fields the caller did not supply (empty strings are unchanged).
func UpsertSkillRepoProgress(database *sql.DB, r SkillRepoProgress) error {
	_, err := database.Exec(`INSERT INTO skill_plan_repos
		(plan_id, repo, update_status, update_detail, review_status, commit_sha, note)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(plan_id, repo) DO UPDATE SET
			update_status = CASE WHEN excluded.update_status != '' THEN excluded.update_status ELSE skill_plan_repos.update_status END,
			update_detail = CASE WHEN excluded.update_detail != '' THEN excluded.update_detail ELSE skill_plan_repos.update_detail END,
			review_status = CASE WHEN excluded.review_status != '' THEN excluded.review_status ELSE skill_plan_repos.review_status END,
			commit_sha = CASE WHEN excluded.commit_sha != '' THEN excluded.commit_sha ELSE skill_plan_repos.commit_sha END,
			note = CASE WHEN excluded.note != '' THEN excluded.note ELSE skill_plan_repos.note END,
			updated_at = CURRENT_TIMESTAMP`,
		r.PlanID, r.Repo, r.UpdateStatus, r.UpdateDetail, r.ReviewStatus, r.CommitSHA, r.Note)
	return err
}

// ListSkillRepoProgress returns the stored progress rows for one plan, ordered
// by repository name.
func ListSkillRepoProgress(database *sql.DB, planID int64) ([]SkillRepoProgress, error) {
	rows, err := database.Query(`SELECT plan_id, repo, update_status, update_detail,
		review_status, commit_sha, note, updated_at FROM skill_plan_repos
		WHERE plan_id = ? ORDER BY repo ASC`, planID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []SkillRepoProgress{}
	for rows.Next() {
		var r SkillRepoProgress
		if err := rows.Scan(&r.PlanID, &r.Repo, &r.UpdateStatus, &r.UpdateDetail,
			&r.ReviewStatus, &r.CommitSHA, &r.Note, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// InsertSkillGitUpdate appends one controlled git operation outcome.
func InsertSkillGitUpdate(database *sql.DB, r SkillGitUpdateRecord) error {
	_, err := database.Exec(`INSERT INTO skill_git_updates
		(plan_id, repo, branch, action, status, detail) VALUES (?, ?, ?, ?, ?, ?)`,
		r.PlanID, r.Repo, r.Branch, r.Action, r.Status, r.Detail)
	return err
}

// ListSkillGitUpdates returns recent controlled git audit entries for one plan.
func ListSkillGitUpdates(database *sql.DB, planID int64, limit int) ([]SkillGitUpdateRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := database.Query(`SELECT id, plan_id, repo, branch, action, status, detail, created_at
		FROM skill_git_updates WHERE plan_id = ? ORDER BY id DESC LIMIT ?`, planID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []SkillGitUpdateRecord{}
	for rows.Next() {
		var r SkillGitUpdateRecord
		if err := rows.Scan(&r.ID, &r.PlanID, &r.Repo, &r.Branch, &r.Action,
			&r.Status, &r.Detail, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
