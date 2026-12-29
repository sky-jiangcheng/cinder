package db

import (
	"database/sql"
	"fmt"
)

// EnsureSkillPlans keeps the legacy v38 table definition for older databases.
// The table is retained, not dropped (ADR-0099); current writes go to the
// generic skill_approvals table. The legacy SkillPlanRecord DTO and its CRUD
// were removed in P3-2: service/binding code uses SkillApprovalRecord instead.
func EnsureSkillPlans(database *sql.DB) error {
	if _, err := database.Exec(`CREATE TABLE IF NOT EXISTS skill_plans (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		skill_name TEXT NOT NULL,
		project TEXT NOT NULL,
		workbook TEXT NOT NULL,
		workbook_sha256 TEXT NOT NULL,
		plan_json TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'pending',
		decision_json TEXT NOT NULL DEFAULT '',
		report_dir TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		decided_at DATETIME
	)`); err != nil {
		return fmt.Errorf("ensure skill_plans: %w", err)
	}
	_, err := database.Exec(`CREATE INDEX IF NOT EXISTS idx_skill_plans_status ON skill_plans(status, id DESC)`)
	return err
}
