package db

import (
	"database/sql"
	"fmt"
)

// SkillRecord is the SQLite metadata for one imported skill package. Assets
// (SKILL.md, scripts/, references/) live on disk under the data directory's
// skills/<name>/ — never inside SQLite.
type SkillRecord struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version"`
	SHA256      string `json:"sha256"`
	Enabled     bool   `json:"enabled"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// EnsureSkills creates the skills metadata table (schema v36).
func EnsureSkills(database *sql.DB) error {
	_, err := database.Exec(`CREATE TABLE IF NOT EXISTS skills (
		name TEXT PRIMARY KEY,
		description TEXT NOT NULL DEFAULT '',
		version TEXT NOT NULL DEFAULT '',
		sha256 TEXT NOT NULL DEFAULT '',
		enabled INTEGER NOT NULL DEFAULT 1,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		return fmt.Errorf("ensure skills: %w", err)
	}
	return nil
}

// UpsertSkill inserts or updates a skill's metadata, preserving created_at on
// upgrade. Enabled is kept on re-import so an upgrade does not silently
// re-enable a skill the user turned off.
func UpsertSkill(database *sql.DB, rec SkillRecord) error {
	_, err := database.Exec(`INSERT INTO skills(name, description, version, sha256, enabled)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET
			description = excluded.description,
			version = excluded.version,
			sha256 = excluded.sha256,
			updated_at = CURRENT_TIMESTAMP`,
		rec.Name, rec.Description, rec.Version, rec.SHA256, boolToInt(rec.Enabled))
	if err != nil {
		return fmt.Errorf("upsert skill %q: %w", rec.Name, err)
	}
	return nil
}

// ListSkills returns imported skills ordered by name. When enabledOnly is true
// only enabled packages are returned.
func ListSkills(database *sql.DB, enabledOnly bool) ([]SkillRecord, error) {
	query := `SELECT name, description, version, sha256, enabled, created_at, updated_at FROM skills`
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
		var r SkillRecord
		var enabled int
		if err := rows.Scan(&r.Name, &r.Description, &r.Version, &r.SHA256, &enabled, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Enabled = enabled != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetSkill returns one skill's metadata, or sql.ErrNoRows.
func GetSkill(database *sql.DB, name string) (SkillRecord, error) {
	var r SkillRecord
	var enabled int
	err := database.QueryRow(`SELECT name, description, version, sha256, enabled, created_at, updated_at FROM skills WHERE name = ?`, name).
		Scan(&r.Name, &r.Description, &r.Version, &r.SHA256, &enabled, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return SkillRecord{}, err
	}
	r.Enabled = enabled != 0
	return r, nil
}

// SetSkillEnabled flips a skill's enabled flag without touching its assets.
func SetSkillEnabled(database *sql.DB, name string, enabled bool) error {
	res, err := database.Exec(`UPDATE skills SET enabled = ?, updated_at = CURRENT_TIMESTAMP WHERE name = ?`, boolToInt(enabled), name)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// DeleteSkill removes a skill's metadata row. The caller removes its asset
// directory separately so a failed DB delete never leaves an orphan row.
func DeleteSkill(database *sql.DB, name string) error {
	res, err := database.Exec(`DELETE FROM skills WHERE name = ?`, name)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
