package db

import (
	"database/sql"
	"fmt"
)

// SkillPlanRecord is one branch-plan approval card (S2 #8). plan_json holds the
// verbatim output of scripts/branch_plan.py — the single source of truth for
// the card, the confirmation gate and the generated manifest. decision_json
// holds the human decision only, never a second copy of the plan.
type SkillPlanRecord struct {
	ID             int64  `json:"id"`
	Skill          string `json:"skill"`
	Project        string `json:"project"`
	Workbook       string `json:"workbook"`
	WorkbookSHA256 string `json:"workbook_sha256"`
	PlanJSON       string `json:"plan_json"`
	Status         string `json:"status"`
	DecisionJSON   string `json:"decision_json"`
	ReportDir      string `json:"report_dir"`
	CreatedAt      string `json:"created_at"`
	DecidedAt      string `json:"decided_at"`
}

// EnsureSkillPlans upgrades schema to v38 with the branch-plan approval table.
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

// InsertSkillPlan stores a freshly parsed, unconfirmed branch plan.
func InsertSkillPlan(database *sql.DB, r SkillPlanRecord) (int64, error) {
	res, err := database.Exec(`INSERT INTO skill_plans(skill_name, project, workbook, workbook_sha256, plan_json)
		VALUES (?, ?, ?, ?, ?)`, r.Skill, r.Project, r.Workbook, r.WorkbookSHA256, r.PlanJSON)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetSkillPlan returns one approval card.
func GetSkillPlan(database *sql.DB, id int64) (SkillPlanRecord, error) {
	row := database.QueryRow(`SELECT id, skill_name, project, workbook, workbook_sha256,
		plan_json, status, decision_json, report_dir, created_at, COALESCE(decided_at, '')
		FROM skill_plans WHERE id = ?`, id)
	var r SkillPlanRecord
	err := row.Scan(&r.ID, &r.Skill, &r.Project, &r.Workbook, &r.WorkbookSHA256,
		&r.PlanJSON, &r.Status, &r.DecisionJSON, &r.ReportDir, &r.CreatedAt, &r.DecidedAt)
	return r, err
}

// ListSkillPlans returns recent cards, newest first, optionally scoped to a project.
func ListSkillPlans(database *sql.DB, project string, limit int) ([]SkillPlanRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	query := `SELECT id, skill_name, project, workbook, workbook_sha256,
		plan_json, status, decision_json, report_dir, created_at, COALESCE(decided_at, '')
		FROM skill_plans`
	args := []any{}
	if project != "" {
		query += ` WHERE project = ?`
		args = append(args, project)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := database.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []SkillPlanRecord{}
	for rows.Next() {
		var r SkillPlanRecord
		if err := rows.Scan(&r.ID, &r.Skill, &r.Project, &r.Workbook, &r.WorkbookSHA256,
			&r.PlanJSON, &r.Status, &r.DecisionJSON, &r.ReportDir, &r.CreatedAt, &r.DecidedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DecideSkillPlan atomically transitions a pending card to approved or rejected.
// A card cannot be decided twice: cross-round reviews always create a new card.
func DecideSkillPlan(database *sql.DB, id int64, status, decisionJSON string) error {
	if status != "approved" && status != "rejected" {
		return fmt.Errorf("invalid skill plan status %q", status)
	}
	res, err := database.Exec(`UPDATE skill_plans SET status = ?, decision_json = ?, decided_at = CURRENT_TIMESTAMP
		WHERE id = ? AND status = 'pending'`, status, decisionJSON, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("skill plan %d is missing or already decided", id)
	}
	return nil
}

// SetSkillPlanReportDir records the timestamped report directory once it is
// created, so the card and its manifest point to the same location.
func SetSkillPlanReportDir(database *sql.DB, id int64, dir string) error {
	res, err := database.Exec(`UPDATE skill_plans SET report_dir = ? WHERE id = ?`, dir, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("skill plan %d is missing", id)
	}
	return nil
}
