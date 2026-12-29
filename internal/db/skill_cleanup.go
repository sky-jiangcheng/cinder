package db

import (
	"database/sql"
	"fmt"
)

// SkillCleanupLogRecord is one audited skill removal (manual, bulk or scheduled).
type SkillCleanupLogRecord struct {
	ID        int64  `json:"id"`
	SkillName string `json:"skill_name"`
	Action    string `json:"action"`
	Reason    string `json:"reason"`
	TrashPath string `json:"trash_path"`
	CreatedAt string `json:"created_at"`
}

// EnsureSkillCleanup upgrades schema to v40: last-used tracking on skills and
// an append-only removal audit log. Columns are added defensively so re-running
// against an already-upgraded database is a no-op.
func EnsureSkillCleanup(database *sql.DB) error {
	rows, err := database.Query(`PRAGMA table_info(skills)`)
	if err != nil {
		return err
	}
	hasLastUsed := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return err
		}
		if name == "last_used_at" {
			hasLastUsed = true
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if !hasLastUsed {
		if _, err := database.Exec(`ALTER TABLE skills ADD COLUMN last_used_at DATETIME`); err != nil {
			return fmt.Errorf("add skills.last_used_at: %w", err)
		}
	}
	_, err = database.Exec(`CREATE TABLE IF NOT EXISTS skill_cleanup_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		skill_name TEXT NOT NULL,
		action TEXT NOT NULL,
		reason TEXT NOT NULL DEFAULT '',
		trash_path TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		return fmt.Errorf("ensure skill_cleanup_log: %w", err)
	}
	_, err = database.Exec(`CREATE INDEX IF NOT EXISTS idx_skill_cleanup_log_name ON skill_cleanup_log(skill_name, id DESC)`)
	return err
}

// InsertSkillCleanupLog appends one removal record.
func InsertSkillCleanupLog(database *sql.DB, r SkillCleanupLogRecord) error {
	_, err := database.Exec(`INSERT INTO skill_cleanup_log(skill_name, action, reason, trash_path)
		VALUES (?, ?, ?, ?)`, r.SkillName, r.Action, r.Reason, r.TrashPath)
	return err
}

// ListSkillCleanupLog returns the most recent removals, newest first.
func ListSkillCleanupLog(database *sql.DB, limit int) ([]SkillCleanupLogRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := database.Query(`SELECT id, skill_name, action, reason, trash_path, created_at
		FROM skill_cleanup_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []SkillCleanupLogRecord{}
	for rows.Next() {
		var r SkillCleanupLogRecord
		if err := rows.Scan(&r.ID, &r.SkillName, &r.Action, &r.Reason, &r.TrashPath, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LatestSkillCleanupAt returns the UTC timestamp of the most recent removal,
// or "" when nothing has been cleaned up yet.
func LatestSkillCleanupAt(database *sql.DB) (string, error) {
	var at sql.NullString
	err := database.QueryRow(`SELECT MAX(created_at) FROM skill_cleanup_log`).Scan(&at)
	return at.String, err
}
