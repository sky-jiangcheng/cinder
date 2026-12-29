package db

import (
	"database/sql"
	"fmt"
)

// EnsureSkillPlanRepos keeps the legacy v39 table definitions for older
// databases. The tables are retained, not dropped (ADR-0099); current writes
// go to the generic approval items and external audit tables. The legacy
// SkillRepoProgress / SkillGitUpdateRecord DTOs and their CRUD were removed in
// P3-2: service/binding code uses SkillApprovalItem / SkillExternalAudit.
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
