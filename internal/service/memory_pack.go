package service

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"repotory/internal/db"
)

// A memory pack is the local-first portability seam: one JSON file holding the
// knowledge layer (notes, approved and pending wiki pages, their links and
// versions) plus the project metadata that names where the content came from.
//
// It is NOT a database dump. Embeddings, FTS indexes, compile jobs and scan
// caches are derived and rebuilt locally; carrying them would make a pack
// unreadable on another machine and turn a small file into a large one.
//
// The schema number is checked on import instead of guessed: a v2 writer must
// not silently feed a v1 reader rows whose columns changed meaning. The sha256
// covers the whole payload with the checksum field empty, so a truncated or
// hand-edited file fails before a single row is written.
const (
	MemoryPackFormat   = "cinder-memory-pack"
	MemoryPackSchema   = 1
	maxMemoryPackBytes = 50 << 20 // generous for 100k-char notes, still bounded
)

type memoryProject struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	RootPath string `json:"root_path"`
}

type memoryNote struct {
	ID        int64  `json:"id"`
	ProjectID int64  `json:"project_id"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Tags      string `json:"tags"`
	Kind      string `json:"kind"`
	Pinned    int    `json:"pinned"`
	Source    string `json:"source"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	Version   int    `json:"version"`
}

type memoryPage struct {
	ID        int64  `json:"id"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Kind      string `json:"kind"`
	ProjectID int64  `json:"project_id"`
	Content   string `json:"content"`
	Status    string `json:"status"`
	Source    string `json:"source"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type memoryLink struct {
	FromPageID int64  `json:"from_page_id"`
	ToPageID   int64  `json:"to_page_id"`
	Relation   string `json:"relation"`
}

type memoryNoteVersion struct {
	NoteID    int64  `json:"note_id"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Tags      string `json:"tags"`
	Kind      string `json:"kind"`
	CreatedAt string `json:"created_at"`
	Version   int    `json:"version"`
}

type memoryPageVersion struct {
	PageID    int64  `json:"page_id"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Kind      string `json:"kind"`
	Source    string `json:"source"`
	CreatedAt string `json:"created_at"`
}

// MemoryPack is the versioned wire format. Checksum uses omitempty so both
// writer and reader hash the exact same bytes (the object with no checksum).
type MemoryPack struct {
	Format       string              `json:"format"`
	Schema       int                 `json:"schema"`
	ExportedAt   string              `json:"exported_at,omitempty"`
	Checksum     string              `json:"checksum,omitempty"`
	Projects     []memoryProject     `json:"projects"`
	Notes        []memoryNote        `json:"notes"`
	WikiPages    []memoryPage        `json:"wiki_pages"`
	PageLinks    []memoryLink        `json:"page_links"`
	NoteVersions []memoryNoteVersion `json:"note_versions"`
	PageVersions []memoryPageVersion `json:"page_versions"`
}

func packChecksum(p *MemoryPack) (string, error) {
	save := p.Checksum
	p.Checksum = ""
	body, err := json.Marshal(p)
	p.Checksum = save
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

// ExportMemoryPack assembles the portable file. Nothing is written: the
// frontend turns this string into a download, same as ExportNoteAsMarkdown.
func (s *Service) ExportMemoryPack() (string, error) {
	p := &MemoryPack{
		Format:     MemoryPackFormat,
		Schema:     MemoryPackSchema,
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
	}
	var err error
	if p.Projects, err = queryMemoryProjects(s.db); err != nil {
		return "", err
	}
	if p.Notes, err = queryMemoryNotes(s.db); err != nil {
		return "", err
	}
	if p.WikiPages, err = queryMemoryPages(s.db); err != nil {
		return "", err
	}
	if p.PageLinks, err = queryMemoryLinks(s.db); err != nil {
		return "", err
	}
	if p.NoteVersions, err = queryMemoryNoteVersions(s.db); err != nil {
		return "", err
	}
	if p.PageVersions, err = queryMemoryPageVersions(s.db); err != nil {
		return "", err
	}
	if p.Checksum, err = packChecksum(p); err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func queryMemoryProjects(db *sql.DB) ([]memoryProject, error) {
	rows, err := db.Query(`SELECT id, name, root_path FROM projects ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memoryProject
	for rows.Next() {
		var p memoryProject
		if err := rows.Scan(&p.ID, &p.Name, &p.RootPath); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func queryMemoryNotes(db *sql.DB) ([]memoryNote, error) {
	rows, err := db.Query(`SELECT id, project_id, title, content, tags, kind, pinned, source, created_at, updated_at, version
		FROM project_notes ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memoryNote
	for rows.Next() {
		var n memoryNote
		if err := rows.Scan(&n.ID, &n.ProjectID, &n.Title, &n.Content, &n.Tags, &n.Kind,
			&n.Pinned, &n.Source, &n.CreatedAt, &n.UpdatedAt, &n.Version); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func queryMemoryPages(db *sql.DB) ([]memoryPage, error) {
	rows, err := db.Query(`SELECT id, slug, title, kind, COALESCE(project_id,0), content, status, source, created_at, updated_at
		FROM wiki_pages ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memoryPage
	for rows.Next() {
		var p memoryPage
		if err := rows.Scan(&p.ID, &p.Slug, &p.Title, &p.Kind, &p.ProjectID, &p.Content,
			&p.Status, &p.Source, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func queryMemoryLinks(db *sql.DB) ([]memoryLink, error) {
	rows, err := db.Query(`SELECT from_page_id, to_page_id, relation FROM page_links ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memoryLink
	for rows.Next() {
		var l memoryLink
		if err := rows.Scan(&l.FromPageID, &l.ToPageID, &l.Relation); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func queryMemoryNoteVersions(db *sql.DB) ([]memoryNoteVersion, error) {
	rows, err := db.Query(`SELECT note_id, title, content, tags, kind, created_at, version FROM note_versions ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memoryNoteVersion
	for rows.Next() {
		var v memoryNoteVersion
		if err := rows.Scan(&v.NoteID, &v.Title, &v.Content, &v.Tags, &v.Kind, &v.CreatedAt, &v.Version); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func queryMemoryPageVersions(db *sql.DB) ([]memoryPageVersion, error) {
	rows, err := db.Query(`SELECT page_id, title, content, kind, source, created_at FROM page_versions ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memoryPageVersion
	for rows.Next() {
		var v memoryPageVersion
		if err := rows.Scan(&v.PageID, &v.Title, &v.Content, &v.Kind, &v.Source, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// parseMemoryPack validates before any write. Both the format name and the
// schema number are checked: a different product's JSON that happens to carry
// our field names must not be imported by accident.
func parseMemoryPack(payload string) (*MemoryPack, error) {
	if len(payload) > maxMemoryPackBytes {
		return nil, fmt.Errorf("memory pack too large: %d bytes (max %d)", len(payload), maxMemoryPackBytes)
	}
	var p MemoryPack
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return nil, fmt.Errorf("invalid memory pack JSON: %w", err)
	}
	if p.Format != MemoryPackFormat {
		return nil, fmt.Errorf("not a cinder memory pack (format %q)", p.Format)
	}
	if p.Schema != MemoryPackSchema {
		return nil, fmt.Errorf("unsupported memory pack schema %d (this build reads %d)", p.Schema, MemoryPackSchema)
	}
	want, err := packChecksum(&p)
	if err != nil {
		return nil, err
	}
	if p.Checksum == "" || p.Checksum != want {
		return nil, fmt.Errorf("memory pack checksum mismatch: file may be truncated or edited")
	}
	return &p, nil
}

// packDedupKey is derived from the content, never from the packed id: the same
// note exported from two instances keeps its meaning even when its row id does
// not. Importing twice is therefore a no-op on the second run.
func packDedupKey(n memoryNote) string {
	sum := sha256.Sum256([]byte(n.Title + "\x00" + n.Content))
	return "mem-pack:" + hex.EncodeToString(sum[:16])
}

// ImportMemoryPack loads a pack into ONE existing project. Content is remapped
// to that project and page ids are rewritten through a map, so a pack from an
// unrelated instance cannot collide with the target's rows. Notes dedupe on a
// content hash and pages on slug; links and versions follow the remapped ids.
func (s *Service) ImportMemoryPack(projectID int64, payload string) (*ImportResult, error) {
	p, err := parseMemoryPack(payload)
	if err != nil {
		return nil, err
	}
	if projectID <= 0 {
		return nil, fmt.Errorf("a target project is required")
	}
	if _, err := db.GetProjectByID(s.db, projectID); err != nil {
		return nil, fmt.Errorf("target project: %w", err)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	result := &ImportResult{}
	noteIDs := make(map[int64]int64, len(p.Notes))
	for _, n := range p.Notes {
		key := packDedupKey(n)
		var existing int64
		err := tx.QueryRow(`SELECT id FROM project_notes WHERE project_id = ? AND idempotency_key = ?`, projectID, key).Scan(&existing)
		if err == nil {
			noteIDs[n.ID] = existing
			result.Skipped++
			continue
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
		res, err := tx.Exec(`INSERT INTO project_notes
			(project_id, title, content, tags, kind, pinned, source, created_at, updated_at, idempotency_key, version)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			projectID, n.Title, n.Content, n.Tags, n.Kind, n.Pinned, n.Source,
			fallbackStamp(n.CreatedAt), fallbackStamp(n.UpdatedAt), key, n.Version)
		if err != nil {
			return nil, fmt.Errorf("insert note %d: %w", n.ID, err)
		}
		newID, err := res.LastInsertId()
		if err != nil {
			return nil, err
		}
		noteIDs[n.ID] = newID
		result.Synced++
	}

	pageIDs := make(map[int64]int64, len(p.WikiPages))
	for _, pg := range p.WikiPages {
		var existing int64
		err := tx.QueryRow(`SELECT id FROM wiki_pages WHERE slug = ?`, pg.Slug).Scan(&existing)
		if err == nil {
			pageIDs[pg.ID] = existing
			result.Skipped++
			continue
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
		kind := pg.Kind
		switch kind {
		case "entity", "concept", "source", "synthesis", "query":
		default:
			kind = "concept"
		}
		status := pg.Status
		if status != "pending" && status != "rejected" {
			status = "approved"
		}
		res, err := tx.Exec(`INSERT INTO wiki_pages
			(slug, title, kind, project_id, content, status, source, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			pg.Slug, pg.Title, kind, projectID, pg.Content, status, pg.Source,
			fallbackStamp(pg.CreatedAt), fallbackStamp(pg.UpdatedAt))
		if err != nil {
			return nil, fmt.Errorf("insert page %d: %w", pg.ID, err)
		}
		newID, err := res.LastInsertId()
		if err != nil {
			return nil, err
		}
		pageIDs[pg.ID] = newID
		result.Synced++
	}

	for _, l := range p.PageLinks {
		from, okFrom := pageIDs[l.FromPageID]
		to, okTo := pageIDs[l.ToPageID]
		if !okFrom || !okTo || from == to {
			continue
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO page_links (from_page_id, to_page_id, relation) VALUES (?, ?, ?)`,
			from, to, l.Relation); err != nil {
			return nil, fmt.Errorf("insert link: %w", err)
		}
	}

	for _, v := range p.NoteVersions {
		id, ok := noteIDs[v.NoteID]
		if !ok {
			continue
		}
		createdAt := fallbackStamp(v.CreatedAt)
		// Notes and pages dedupe on stable keys; versions must follow the same
		// rule, otherwise a second import silently doubles the history.
		var seen int
		err := tx.QueryRow(`SELECT 1 FROM note_versions
			WHERE note_id = ? AND title = ? AND content = ? AND tags = ? AND kind = ? AND created_at = ? AND version = ? LIMIT 1`,
			id, v.Title, v.Content, v.Tags, v.Kind, createdAt, v.Version).Scan(&seen)
		if err == nil {
			continue
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
		if _, err := tx.Exec(`INSERT INTO note_versions (note_id, title, content, tags, kind, created_at, version)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, v.Title, v.Content, v.Tags, v.Kind, createdAt, v.Version); err != nil {
			return nil, fmt.Errorf("insert note version: %w", err)
		}
	}

	for _, v := range p.PageVersions {
		id, ok := pageIDs[v.PageID]
		if !ok {
			continue
		}
		createdAt := fallbackStamp(v.CreatedAt)
		var seen int
		err := tx.QueryRow(`SELECT 1 FROM page_versions
			WHERE page_id = ? AND title = ? AND content = ? AND kind = ? AND source = ? AND created_at = ? LIMIT 1`,
			id, v.Title, v.Content, v.Kind, v.Source, createdAt).Scan(&seen)
		if err == nil {
			continue
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
		if _, err := tx.Exec(`INSERT INTO page_versions (page_id, title, content, kind, source, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			id, v.Title, v.Content, v.Kind, v.Source, createdAt); err != nil {
			return nil, fmt.Errorf("insert page version: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}

func fallbackStamp(s string) string {
	if strings.TrimSpace(s) == "" {
		return time.Now().UTC().Format("2006-01-02 15:04:05")
	}
	return s
}
