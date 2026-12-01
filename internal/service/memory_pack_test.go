package service

import (
	"encoding/json"
	"strings"
	"testing"

	"repotory/internal/db"
)

func seedMemoryPackSource(t *testing.T, svc *Service) int64 {
	t.Helper()
	pid := seedProject(t, svc.db, "pack-source", "/tmp/pack-source")
	if _, err := db.CreateNoteEx(svc.db, pid, "决策", "用 SQLite 做 SSOT", "adr", "knowledge", "manual"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.db.Exec(`INSERT INTO wiki_pages (slug, title, kind, project_id, content, status, source)
		VALUES ('pack-page', 'Pack page', 'concept', ?, 'body', 'approved', 'manual')`, pid); err != nil {
		t.Fatal(err)
	}
	var pageID int64
	if err := svc.db.QueryRow(`SELECT id FROM wiki_pages WHERE slug = 'pack-page'`).Scan(&pageID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.db.Exec(`INSERT INTO wiki_pages (slug, title, kind, project_id, content, status, source)
		VALUES ('pack-page-2', 'Pack page 2', 'concept', ?, 'body 2', 'approved', 'manual')`, pid); err != nil {
		t.Fatal(err)
	}
	var pageID2 int64
	if err := svc.db.QueryRow(`SELECT id FROM wiki_pages WHERE slug = 'pack-page-2'`).Scan(&pageID2); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.db.Exec(`INSERT INTO page_links (from_page_id, to_page_id, relation) VALUES (?, ?, 'ref')`, pageID, pageID2); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.db.Exec(`INSERT INTO note_versions (note_id, title, content, version) VALUES
		((SELECT id FROM project_notes WHERE project_id = ? LIMIT 1), '决策', 'older body', 1)`, pid); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.db.Exec(`INSERT INTO page_versions (page_id, title, content, kind) VALUES (?, 'Pack page', 'older', 'concept')`, pageID); err != nil {
		t.Fatal(err)
	}
	return pid
}

func TestExportMemoryPack(t *testing.T) {
	svc, _ := setupService(t)
	seedMemoryPackSource(t, svc)

	raw, err := svc.ExportMemoryPack()
	if err != nil {
		t.Fatal(err)
	}
	var p MemoryPack
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("invalid pack JSON: %v", err)
	}
	if p.Format != MemoryPackFormat || p.Schema != MemoryPackSchema || p.Checksum == "" {
		t.Fatalf("missing format/schema/checksum: %+v", p)
	}
	if len(p.Notes) == 0 || len(p.WikiPages) < 2 || len(p.PageLinks) == 0 || len(p.NoteVersions) == 0 || len(p.PageVersions) == 0 {
		t.Fatalf("incomplete pack: notes=%d pages=%d links=%d noteVers=%d pageVers=%d",
			len(p.Notes), len(p.WikiPages), len(p.PageLinks), len(p.NoteVersions), len(p.PageVersions))
	}
	if len(p.Projects) == 0 {
		t.Fatal("project provenance missing")
	}
}

func TestMemoryPackValidation(t *testing.T) {
	svc, _ := setupService(t)
	seedMemoryPackSource(t, svc)
	raw, err := svc.ExportMemoryPack()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseMemoryPack(raw); err != nil {
		t.Fatalf("own pack rejected: %v", err)
	}

	var p MemoryPack
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	p.Format = "other-tool"
	bad, _ := json.Marshal(p)
	if _, err := parseMemoryPack(string(bad)); err == nil || !strings.Contains(err.Error(), "not a cinder memory pack") {
		t.Fatalf("foreign format accepted: %v", err)
	}

	p = MemoryPack{}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	p.Schema++
	bad, _ = json.Marshal(p)
	if _, err := parseMemoryPack(string(bad)); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("future schema accepted: %v", err)
	}

	p = MemoryPack{}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	p.Notes[0].Content += "tampered"
	bad, _ = json.Marshal(p)
	if _, err := parseMemoryPack(string(bad)); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("edited pack accepted: %v", err)
	}

	if _, err := parseMemoryPack(strings.Repeat("x", maxMemoryPackBytes+1)); err == nil {
		t.Fatal("oversized pack accepted")
	}
}

func TestImportMemoryPackIsIdempotentAndRemapsLinks(t *testing.T) {
	// Two independent in-memory databases: a pack from another Cinder install.
	srcSvc, _ := setupService(t)
	seedMemoryPackSource(t, srcSvc)
	raw, err := srcSvc.ExportMemoryPack()
	if err != nil {
		t.Fatal(err)
	}
	svc, _ := setupService(t)
	target := seedProject(t, svc.db, "pack-target", "/tmp/pack-target")

	first, err := svc.ImportMemoryPack(target, raw)
	if err != nil {
		t.Fatal(err)
	}
	if first.Synced == 0 || first.Skipped != 0 {
		t.Fatalf("first import = %+v", first)
	}

	var notes, pages, links, noteVers, pageVers int
	for _, q := range []struct {
		sql string
		out *int
	}{
		{`SELECT COUNT(*) FROM project_notes WHERE project_id = ?`, &notes},
		{`SELECT COUNT(*) FROM wiki_pages WHERE project_id = ?`, &pages},
		{`SELECT COUNT(*) FROM page_links`, &links},
		{`SELECT COUNT(*) FROM note_versions`, &noteVers},
		{`SELECT COUNT(*) FROM page_versions`, &pageVers},
	} {
		if err := svc.db.QueryRow(q.sql, target).Scan(q.out); err != nil {
			t.Fatal(err)
		}
	}
	if notes == 0 || pages == 0 || links == 0 || noteVers == 0 || pageVers == 0 {
		t.Fatalf("import lost data: notes=%d pages=%d links=%d noteVers=%d pageVers=%d", notes, pages, links, noteVers, pageVers)
	}
	// The two ADR pages in the pack point at each other; the link must have been
	// rebuilt through the new ids, not silently dropped.
	var crossLinks int
	if err := svc.db.QueryRow(`SELECT COUNT(*) FROM page_links l JOIN wiki_pages a ON a.id = l.from_page_id
		JOIN wiki_pages b ON b.id = l.to_page_id WHERE a.project_id = ? AND b.project_id = ?`, target, target).Scan(&crossLinks); err != nil {
		t.Fatal(err)
	}
	if crossLinks == 0 {
		t.Fatal("page links were not remapped to imported pages")
	}

	second, err := svc.ImportMemoryPack(target, raw)
	if err != nil {
		t.Fatal(err)
	}
	if second.Synced != 0 || second.Skipped == 0 {
		t.Fatalf("second import must dedupe: %+v", second)
	}
	var notesAfter int
	if err := svc.db.QueryRow(`SELECT COUNT(*) FROM project_notes WHERE project_id = ?`, target).Scan(&notesAfter); err != nil {
		t.Fatal(err)
	}
	if notesAfter != notes {
		t.Fatalf("repeat import duplicated notes: %d -> %d", notes, notesAfter)
	}
	var noteVersAfter, pageVersAfter int
	if err := svc.db.QueryRow(`SELECT COUNT(*) FROM note_versions`).Scan(&noteVersAfter); err != nil {
		t.Fatal(err)
	}
	if err := svc.db.QueryRow(`SELECT COUNT(*) FROM page_versions`).Scan(&pageVersAfter); err != nil {
		t.Fatal(err)
	}
	if noteVersAfter != noteVers || pageVersAfter != pageVers {
		t.Fatalf("repeat import duplicated history: noteVers %d -> %d, pageVers %d -> %d",
			noteVers, noteVersAfter, pageVers, pageVersAfter)
	}
}

func TestImportMemoryPackRejectsWithoutTarget(t *testing.T) {
	svc, _ := setupService(t)
	raw, err := svc.ExportMemoryPack()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ImportMemoryPack(0, raw); err == nil {
		t.Fatal("import without a target project accepted")
	}
}
