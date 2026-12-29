package db

import (
	"database/sql"
	"fmt"
)

// SkillApprovalRecord is one generic human approval card (ADR-0099). It replaces
// the sample-specific skill_plans row: inputs, plan snapshot and decision are
// generic JSON objects, with no workbook/branch columns baked in.
type SkillApprovalRecord struct {
	ID         int64  `json:"id"`
	Skill      string `json:"skill"`
	Title      string `json:"title"`
	InputsJSON string `json:"inputs_json"`
	PlanJSON   string `json:"plan_json"`
	PlanSHA256 string `json:"plan_sha256"`
	Status     string `json:"status"`
	DecisionJSON string `json:"decision_json"`
	ReportDir  string `json:"report_dir"`
	CreatedAt  string `json:"created_at"`
	DecidedAt  string `json:"decided_at"`
}

// SkillApprovalItem is one generic progress item under an approval card. The
// item may be a repository, file, entry or any work unit; its status set comes
// from the skill manifest, and sample facts ride in PayloadJSON.
type SkillApprovalItem struct {
	ApprovalID int64  `json:"approval_id"`
	ItemKey    string `json:"item_key"`
	Status     string `json:"status"`
	Detail     string `json:"detail"`
	PayloadJSON string `json:"payload_json"`
	UpdatedAt  string `json:"updated_at"`
}

// SkillExternalAudit is one append-only record of a controlled external action
// (currently provider "git"). Provider/action/target are generic; repo/branch
// semantics stay in the provider layer.
type SkillExternalAudit struct {
	ID         int64  `json:"id"`
	ApprovalID int64  `json:"approval_id"`
	Provider   string `json:"provider"`
	ItemKey    string `json:"item_key"`
	Action     string `json:"action"`
	Target     string `json:"target"`
	Status     string `json:"status"`
	Detail     string `json:"detail"`
	CreatedAt  string `json:"created_at"`
}

// EnsureSkillApprovals upgrades schema to v41: generic approval cards, generic
// progress items and the external-action audit trail (ADR-0099). The legacy
// v38/v39 tables are retained, not dropped; this migration only adds the new
// tables.
func EnsureSkillApprovals(database *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS skill_approvals (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			skill_name TEXT NOT NULL,
			title TEXT NOT NULL DEFAULT '',
			inputs_json TEXT NOT NULL DEFAULT '{}',
			plan_json TEXT NOT NULL,
			plan_sha256 TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			decision_json TEXT NOT NULL DEFAULT '',
			report_dir TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			decided_at DATETIME
		)`,
		`CREATE INDEX IF NOT EXISTS idx_skill_approvals_status ON skill_approvals(status, id DESC)`,
		`CREATE TABLE IF NOT EXISTS skill_approval_items (
			approval_id INTEGER NOT NULL REFERENCES skill_approvals(id) ON DELETE CASCADE,
			item_key TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'pending',
			detail TEXT NOT NULL DEFAULT '',
			payload_json TEXT NOT NULL DEFAULT '{}',
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (approval_id, item_key)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_skill_approval_items_approval ON skill_approval_items(approval_id, item_key)`,
		`CREATE TABLE IF NOT EXISTS skill_external_audits (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			approval_id INTEGER NOT NULL REFERENCES skill_approvals(id) ON DELETE CASCADE,
			provider TEXT NOT NULL DEFAULT 'git',
			item_key TEXT NOT NULL,
			action TEXT NOT NULL,
			target TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			detail TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_skill_external_audits_approval ON skill_external_audits(approval_id, id DESC)`,
	}
	for _, stmt := range stmts {
		if _, err := database.Exec(stmt); err != nil {
			return fmt.Errorf("ensure skill_approvals: %w", err)
		}
	}
	return nil
}

// InsertSkillApproval stores a freshly parsed, unconfirmed approval card.
func InsertSkillApproval(database *sql.DB, r SkillApprovalRecord) (int64, error) {
	res, err := database.Exec(`INSERT INTO skill_approvals
		(skill_name, title, inputs_json, plan_json, plan_sha256, status)
		VALUES (?, ?, ?, ?, ?, 'pending')`,
		r.Skill, r.Title, r.InputsJSON, r.PlanJSON, r.PlanSHA256)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetSkillApproval returns one approval card.
func GetSkillApproval(database *sql.DB, id int64) (SkillApprovalRecord, error) {
	row := database.QueryRow(`SELECT id, skill_name, title, inputs_json, plan_json,
		plan_sha256, status, decision_json, report_dir, created_at, COALESCE(decided_at, '')
		FROM skill_approvals WHERE id = ?`, id)
	var r SkillApprovalRecord
	err := row.Scan(&r.ID, &r.Skill, &r.Title, &r.InputsJSON, &r.PlanJSON,
		&r.PlanSHA256, &r.Status, &r.DecisionJSON, &r.ReportDir, &r.CreatedAt, &r.DecidedAt)
	return r, err
}

// ListSkillApprovals returns recent cards, newest first, optionally scoped to
// one skill.
func ListSkillApprovals(database *sql.DB, skill string, limit int) ([]SkillApprovalRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	query := `SELECT id, skill_name, title, inputs_json, plan_json, plan_sha256,
		status, decision_json, report_dir, created_at, COALESCE(decided_at, '')
		FROM skill_approvals`
	args := []any{}
	if skill != "" {
		query += ` WHERE skill_name = ?`
		args = append(args, skill)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := database.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []SkillApprovalRecord{}
	for rows.Next() {
		var r SkillApprovalRecord
		if err := rows.Scan(&r.ID, &r.Skill, &r.Title, &r.InputsJSON, &r.PlanJSON,
			&r.PlanSHA256, &r.Status, &r.DecisionJSON, &r.ReportDir, &r.CreatedAt, &r.DecidedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LatestApprovedSkillApproval returns the newest approved card for a skill, or
// sql.ErrNoRows when none.
func LatestApprovedSkillApproval(database *sql.DB, skill string) (SkillApprovalRecord, error) {
	row := database.QueryRow(`SELECT id, skill_name, title, inputs_json, plan_json,
		plan_sha256, status, decision_json, report_dir, created_at, COALESCE(decided_at, '')
		FROM skill_approvals WHERE skill_name = ? AND status = 'approved'
		ORDER BY id DESC LIMIT 1`, skill)
	var r SkillApprovalRecord
	err := row.Scan(&r.ID, &r.Skill, &r.Title, &r.InputsJSON, &r.PlanJSON,
		&r.PlanSHA256, &r.Status, &r.DecisionJSON, &r.ReportDir, &r.CreatedAt, &r.DecidedAt)
	return r, err
}

// DecideSkillApproval atomically transitions a pending card to approved or
// rejected. A card cannot be decided twice: a new round always creates a card.
func DecideSkillApproval(database *sql.DB, id int64, status, decisionJSON string) error {
	if status != "approved" && status != "rejected" {
		return fmt.Errorf("invalid skill approval status %q", status)
	}
	res, err := database.Exec(`UPDATE skill_approvals SET status = ?, decision_json = ?,
		decided_at = CURRENT_TIMESTAMP WHERE id = ? AND status = 'pending'`, status, decisionJSON, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("skill approval %d is missing or already decided", id)
	}
	return nil
}

// SetSkillApprovalReportDir records the timestamped report directory once it is
// created, so the card and its manifest point to the same location.
func SetSkillApprovalReportDir(database *sql.DB, id int64, dir string) error {
	res, err := database.Exec(`UPDATE skill_approvals SET report_dir = ? WHERE id = ?`, dir, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("skill approval %d is missing", id)
	}
	return nil
}

// UpsertSkillApprovalItem writes one progress item without overwriting fields
// the caller did not supply (empty strings / empty payload are unchanged).
func UpsertSkillApprovalItem(database *sql.DB, r SkillApprovalItem) error {
	payload := r.PayloadJSON
	if payload == "" {
		payload = "{}"
	}
	_, err := database.Exec(`INSERT INTO skill_approval_items
		(approval_id, item_key, status, detail, payload_json)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(approval_id, item_key) DO UPDATE SET
			status = CASE WHEN excluded.status != '' THEN excluded.status ELSE skill_approval_items.status END,
			detail = CASE WHEN excluded.detail != '' THEN excluded.detail ELSE skill_approval_items.detail END,
			payload_json = CASE WHEN excluded.payload_json != '{}' THEN excluded.payload_json ELSE skill_approval_items.payload_json END,
			updated_at = CURRENT_TIMESTAMP`,
		r.ApprovalID, r.ItemKey, r.Status, r.Detail, payload)
	return err
}

// ListSkillApprovalItems returns stored progress items for one approval, ordered
// by item key.
func ListSkillApprovalItems(database *sql.DB, approvalID int64) ([]SkillApprovalItem, error) {
	rows, err := database.Query(`SELECT approval_id, item_key, status, detail, payload_json, updated_at
		FROM skill_approval_items WHERE approval_id = ? ORDER BY item_key ASC`, approvalID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []SkillApprovalItem{}
	for rows.Next() {
		var r SkillApprovalItem
		if err := rows.Scan(&r.ApprovalID, &r.ItemKey, &r.Status, &r.Detail, &r.PayloadJSON, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// InsertSkillExternalAudit appends one controlled external-action outcome.
func InsertSkillExternalAudit(database *sql.DB, r SkillExternalAudit) error {
	_, err := database.Exec(`INSERT INTO skill_external_audits
		(approval_id, provider, item_key, action, target, status, detail)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		r.ApprovalID, r.Provider, r.ItemKey, r.Action, r.Target, r.Status, r.Detail)
	return err
}

// ListSkillExternalAudits returns recent external-action audits for one approval.
func ListSkillExternalAudits(database *sql.DB, approvalID int64, limit int) ([]SkillExternalAudit, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := database.Query(`SELECT id, approval_id, provider, item_key, action, target, status, detail, created_at
		FROM skill_external_audits WHERE approval_id = ? ORDER BY id DESC LIMIT ?`, approvalID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []SkillExternalAudit{}
	for rows.Next() {
		var r SkillExternalAudit
		if err := rows.Scan(&r.ID, &r.ApprovalID, &r.Provider, &r.ItemKey, &r.Action, &r.Target, &r.Status, &r.Detail, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
