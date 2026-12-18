package service

import (
	"log"
	"strings"

	"repotory/internal/db"
	"repotory/internal/importers/codex"
)

// Session log timeline — the log family's own home on the knowledge page
// (2026-12-17), the session-import counterpart of the handoff timeline.
//
// The shape is deliberately the same: session importers (codex, opencode,
// codebuddy, cursor, hermes) write one kind=log transcript per session, and
// one transcript per session drowned the notes grid exactly the way one
// capture per session drowned it before handoffs got their timeline — the
// grid now excludes kind=log and this reader owns the rows. The entry carries
// a source field where the handoff card carries the auto-captured badge:
// which agent produced the transcript is the one provenance bit a log card
// needs.
//
// This is NOT the memory ring's session surface (D25 stays content-free);
// like the handoff timeline it is a READER over notes the agent already
// reaches through notes_list/notes_read.
type SessionLogTimelineEntry struct {
	NoteID      int64  `json:"note_id"`
	ProjectID   int64  `json:"project_id"`
	ProjectName string `json:"project_name"`
	Source      string `json:"source"`
	Title       string `json:"title"`
	Excerpt     string `json:"excerpt"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// maxSessionLogTimelineLimit caps one response, the same discipline as the
// handoff timeline: the frontend asks for progressively larger windows, so
// the cap keeps a careless limit=999999 from dragging every log body out of
// SQLite in a single call.
const maxSessionLogTimelineLimit = 200

// ListSessionLogTimeline returns session-log notes across ALL projects,
// newest first, as the timeline's cards. limit<=0 takes the handoff
// timeline's default window; larger asks are clamped. Like the handoff
// timeline it degrades on a database error — a log line and an empty
// timeline instead of failing the page the timeline sits inside.
func (s *Service) ListSessionLogTimeline(limit int) []SessionLogTimelineEntry {
	if limit <= 0 {
		limit = defaultRecentHandoffLimit
	}
	if limit > maxSessionLogTimelineLimit {
		limit = maxSessionLogTimelineLimit
	}
	notes, err := db.ListRecentLogNotes(s.db, 0, limit)
	if err != nil {
		log.Printf("ListSessionLogTimeline: %v", err)
		return nil
	}
	out := make([]SessionLogTimelineEntry, 0, len(notes))
	for _, n := range notes {
		out = append(out, SessionLogTimelineEntry{
			NoteID:      n.ID,
			ProjectID:   n.ProjectID,
			ProjectName: n.ProjectName,
			Source:      n.Source,
			Title:       n.Title,
			Excerpt:     sessionLogExcerpt(n.Content),
			CreatedAt:   n.CreatedAt,
			UpdatedAt:   n.UpdatedAt,
		})
	}
	return out
}

// promptSectionHeads / replySectionHeads are the section names each
// importer's renderNote writes, in preference order. Prompt sections come
// first because they say what the session was asked to do — the one line a
// session card is recognised by.
var (
	promptSectionHeads = []string{"首次指令", "首条提问", "首次请求"}
	replySectionHeads  = []string{"最近回复", "末条回复", "摘要"}
)

// sessionLogExcerpt picks the readable preview line out of an
// importer-rendered log body. The bodies open with a provenance header and a
// metadata preamble ("> 由 Cinder 从 … 自动导入", "**工作目录**"), which must
// never become the preview; the content lives in named "## " sections. The
// prompt section goes through codex.StripBoilerplate so legacy rows that
// still open with an envelope chain preview their actual prompt — one strip
// implementation for import and display (v35's private copy in internal/db
// covers the one consumer that cannot import this package). Falls back to
// the reply section, then to the whole-body fold, so a body of unknown shape
// still previews something.
func sessionLogExcerpt(content string) string {
	for _, head := range promptSectionHeads {
		if text, ok := markdownSection(content, head); ok {
			if stripped := codex.StripBoilerplate(text); strings.TrimSpace(stripped) != "" {
				return excerpt(stripped)
			}
		}
	}
	for _, head := range replySectionHeads {
		if text, ok := markdownSection(content, head); ok {
			if strings.TrimSpace(text) != "" {
				return excerpt(text)
			}
		}
	}
	return excerpt(content)
}

// markdownSection returns the body of the "## <head>" section (head matched
// at line start, body running to the next section header or the end), with
// surrounding whitespace trimmed. ok=false when no such section exists.
func markdownSection(content, head string) (string, bool) {
	marker := "## " + head
	for from := 0; ; {
		rel := strings.Index(content[from:], marker)
		if rel < 0 {
			return "", false
		}
		i := from + rel
		if i > 0 && content[i-1] != '\n' {
			from = i + 1
			continue // not a line start: a mention inside body text
		}
		start := i + len(marker)
		end := len(content)
		if idx := strings.Index(content[start:], "\n## "); idx >= 0 {
			end = start + idx
		}
		return strings.TrimSpace(content[start:end]), true
	}
}
