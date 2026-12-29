package db

import (
	"database/sql"
	"fmt"
)

// SkillRecord is the SQLite metadata for one imported skill package. Assets
// (SKILL.md, scripts/, references/) live on disk under the data directory's
// skills/<name>/ — never inside SQLite.
type SkillRecord struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Version      string `json:"version"`
	SHA256       string `json:"sha256"`
	Enabled      bool   `json:"enabled"`
	AllowScripts bool   `json:"allow_scripts"`
	// Source records the agent the package was installed from (e.g. "claude",
	// "codex"), or "" when imported from a zip. SourcePath is the source
	// directory a local import was copied from; empty for zip imports.
	Source     string `json:"source"`
	SourcePath string `json:"source_path"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
	LastUsedAt string `json:"last_used_at"`
}

// SkillRunRecord is one audited script invocation (S2). Output is an excerpt,
// never a full unbounded transcript.
type SkillRunRecord struct {
	ID         int64  `json:"id"`
	Skill      string `json:"skill"`
	Script     string `json:"script"`
	Args       string `json:"args"`
	ExitCode   int    `json:"exit_code"`
	Output     string `json:"output"`
	DurationMs int64  `json:"duration_ms"`
	Source     string `json:"source"`
	CreatedAt  string `json:"created_at"`
}

const skillSelectCols = `name, description, version, sha256, enabled, allow_scripts, source, source_path, created_at, updated_at, last_used_at`

// EnsureSkills creates the skills metadata table (schema v36).
func EnsureSkills(database *sql.DB) error {
	_, err := database.Exec(`CREATE TABLE IF NOT EXISTS skills (
		name TEXT PRIMARY KEY,
		description TEXT NOT NULL DEFAULT '',
		version TEXT NOT NULL DEFAULT '',
		sha256 TEXT NOT NULL DEFAULT '',
		enabled INTEGER NOT NULL DEFAULT 1,
		source TEXT NOT NULL DEFAULT '',
		source_path TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		return fmt.Errorf("ensure skills: %w", err)
	}
	return nil
}

// EnsureSkillsS2 upgrades schema to v37: per-skill script opt-in plus the
// append-only execution audit log. Columns are added defensively so re-running
// against an already-upgraded database is a no-op.
func EnsureSkillsS2(database *sql.DB) error {
	if err := EnsureSkills(database); err != nil {
		return err
	}
	rows, err := database.Query(`PRAGMA table_info(skills)`)
	if err != nil {
		return err
	}
	hasAllow := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return err
		}
		if name == "allow_scripts" {
			hasAllow = true
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if !hasAllow {
		if _, err := database.Exec(`ALTER TABLE skills ADD COLUMN allow_scripts INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("add skills.allow_scripts: %w", err)
		}
	}
	_, err = database.Exec(`CREATE TABLE IF NOT EXISTS skill_runs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		skill_name TEXT NOT NULL,
		script TEXT NOT NULL,
		args TEXT NOT NULL DEFAULT '',
		exit_code INTEGER NOT NULL DEFAULT 0,
		output TEXT NOT NULL DEFAULT '',
		duration_ms INTEGER NOT NULL DEFAULT 0,
		source TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);`)
	if err != nil {
		return fmt.Errorf("ensure skill_runs: %w", err)
	}
	_, err = database.Exec(`CREATE INDEX IF NOT EXISTS idx_skill_runs_skill ON skill_runs(skill_name, id DESC)`)
	return err
}

// EnsureSkillsSource upgrades schema to v42: provenance columns recording the
// agent a package was installed from and the source directory a local import
// was copied from. Defensive ALTER: re-running against an already-upgraded
// database is a no-op.
func EnsureSkillsSource(database *sql.DB) error {
	rows, err := database.Query(`PRAGMA table_info(skills)`)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return err
		}
		have[name] = true
	}
	_ = rows.Close()
	for _, col := range []string{"source", "source_path"} {
		if !have[col] {
			if _, err := database.Exec(`ALTER TABLE skills ADD COLUMN ` + col + ` TEXT NOT NULL DEFAULT ''`); err != nil {
				return fmt.Errorf("add skills."+col+": %w", err)
			}
		}
	}
	return nil
}

// UpsertSkill inserts or updates a skill's metadata, preserving created_at on
// upgrade. Enabled and AllowScripts are kept on re-import so an upgrade does
// not silently re-enable a skill or grant script permission the user withheld.
func UpsertSkill(database *sql.DB, rec SkillRecord) error {
	_, err := database.Exec(`INSERT INTO skills(name, description, version, sha256, enabled, source, source_path)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET
			description = excluded.description,
			version = excluded.version,
			sha256 = excluded.sha256,
			source = excluded.source,
			source_path = excluded.source_path,
			updated_at = CURRENT_TIMESTAMP`,
		rec.Name, rec.Description, rec.Version, rec.SHA256, boolToInt(rec.Enabled),
		rec.Source, rec.SourcePath)
	if err != nil {
		return fmt.Errorf("upsert skill %q: %w", rec.Name, err)
	}
	return nil
}

// ListSkills returns imported skills ordered by name. When enabledOnly is true
// only enabled packages are returned.
func ListSkills(database *sql.DB, enabledOnly bool) ([]SkillRecord, error) {
	query := `SELECT ` + skillSelectCols + ` FROM skills`
	if enabledOnly {
		query += ` WHERE enabled = 1`
	}
	query += ` ORDER BY name`
	rows, err := database.Query(query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []SkillRecord{}
	for rows.Next() {
		r, err := scanSkill(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetSkill returns one skill's metadata, or sql.ErrNoRows.
func GetSkill(database *sql.DB, name string) (SkillRecord, error) {
	row := database.QueryRow(`SELECT `+skillSelectCols+` FROM skills WHERE name = ?`, name)
	r, err := scanSkill(row)
	if err == sql.ErrNoRows {
		return SkillRecord{}, err
	}
	if err != nil {
		return SkillRecord{}, fmt.Errorf("get skill %q: %w", name, err)
	}
	return r, nil
}

type skillScanner interface {
	Scan(dest ...any) error
}

func scanSkill(row skillScanner) (SkillRecord, error) {
	var r SkillRecord
	var enabled, allow int
	var lastUsed, source, sourcePath sql.NullString
	if err := row.Scan(&r.Name, &r.Description, &r.Version, &r.SHA256, &enabled, &allow,
		&source, &sourcePath, &r.CreatedAt, &r.UpdatedAt, &lastUsed); err != nil {
		return SkillRecord{}, err
	}
	r.Enabled = enabled != 0
	r.AllowScripts = allow != 0
	r.LastUsedAt = lastUsed.String
	r.Source = source.String
	r.SourcePath = sourcePath.String
	return r, nil
}

// TouchSkillUsed records the most recent time a package was loaded or run.
// It drives idle-based cleanup; failures are ignored by callers so bookkeeping
// never blocks a skill invocation.
func TouchSkillUsed(database *sql.DB, name string) error {
	_, err := database.Exec(`UPDATE skills SET last_used_at = CURRENT_TIMESTAMP WHERE name = ?`, name)
	return err
}

// SetSkillEnabled flips a skill's enabled flag without touching its assets.
func SetSkillEnabled(database *sql.DB, name string, enabled bool) error {
	res, err := database.Exec(`UPDATE skills SET enabled = ?, updated_at = CURRENT_TIMESTAMP WHERE name = ?`, boolToInt(enabled), name)
	if err != nil {
		return err
	}
	return requireSkillRow(res, name)
}

// SetSkillScriptsAllowed is the per-skill opt-in for S2 script execution.
// It defaults to off and is never granted by import or upgrade.
func SetSkillScriptsAllowed(database *sql.DB, name string, allowed bool) error {
	res, err := database.Exec(`UPDATE skills SET allow_scripts = ?, updated_at = CURRENT_TIMESTAMP WHERE name = ?`, boolToInt(allowed), name)
	if err != nil {
		return err
	}
	return requireSkillRow(res, name)
}

// DeleteSkill removes a skill's metadata row. The caller removes its asset
// directory separately so a failed DB delete never leaves an orphan row.
func DeleteSkill(database *sql.DB, name string) error {
	res, err := database.Exec(`DELETE FROM skills WHERE name = ?`, name)
	if err != nil {
		return err
	}
	return requireSkillRow(res, name)
}

func requireSkillRow(res sql.Result, name string) error {
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// InsertSkillRun appends one script-execution audit row.
func InsertSkillRun(database *sql.DB, r SkillRunRecord) error {
	_, err := database.Exec(`INSERT INTO skill_runs(skill_name, script, args, exit_code, output, duration_ms, source)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		r.Skill, r.Script, r.Args, r.ExitCode, r.Output, r.DurationMs, r.Source)
	return err
}

// ListSkillRuns returns the most recent script executions, newest first.
func ListSkillRuns(database *sql.DB, limit int) ([]SkillRunRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := database.Query(`SELECT id, skill_name, script, args, exit_code, output, duration_ms, source, created_at
		FROM skill_runs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []SkillRunRecord{}
	for rows.Next() {
		var r SkillRunRecord
		if err := rows.Scan(&r.ID, &r.Skill, &r.Script, &r.Args, &r.ExitCode, &r.Output, &r.DurationMs, &r.Source, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
