package db

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"
)

// v35 data migration — clean the session-log rows the pre-2026-10-21 codex
// importer wrote, before stripBoilerplate taught it to peel the injected
// envelope chain off the first user message. Every such note carries the
// Codex environment envelope (<environment_context>: cwd, shell, the full
// sandbox-permission XML tree) inside its "## 首次指令" section, and the ones
// whose first message was envelope-only carry "<environment_context> · <id8>"
// as their TITLE — the exact "unreadable boilerplate" shape the 2.39 title
// formula was written to stop producing. The live library held 46 such rows
// (41 envelope-titled, 5 AGENTS.md-snapshot-titled); the rename that was
// supposed to fix them "on the next import" never fired, because the
// rollout files they came from are gone or archived, so a migration is the
// only reliable repair.
//
// What it does, per kind='log' source='codex' row whose content still carries
// the envelope:
//   - the "## 首次指令" section is stripped of its leading envelope chain
//     (<tag>…</tag> blocks and "# AGENTS.md instructions …" headings — the
//     same shapes codex.stripBoilerplate handles; duplicated here because
//     internal/db cannot import internal/importers, which import db);
//     when nothing readable remains the whole section is dropped;
//   - a junk title ("<environment_context> · …" / "… AGENTS.md instructions …")
//     is renamed to the title the current formula would produce from the
//     cleaned first-prompt line — snippet(≤60 runes) + " · " + the id suffix
//     already in the old title — falling back to "Codex 会话 · <id8>", and
//     "#2"/"#3" variants when a name is taken inside the same project.
//
// The renamed title deliberately reuses the OLD id suffix (the UUIDv7
// timestamp head), not the current formula's random segment: the suffix is
// what the row already had, and — more importantly — codex.legacyCandidates
// lists "<stripped snippet> · <id8>" as a legacy title, so if the rollout
// file ever comes back the re-import finds THIS row and renames it in place
// instead of inserting a duplicate.
//
// Idempotent by predicate: after one pass no codex log row contains the
// envelope, so the scan matches nothing on re-run. The UPDATE fires the
// project_notes_fts_au trigger (FTS re-index) and the project_notes_embed_au
// trigger (re-embed queued) — search and semantic recall stop matching the
// boilerplate on the same open. updated_at is deliberately left alone: the
// repair must not rewrite when the session happened.

func migrateV35CleanLegacySessionLogs(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.Query(
		`SELECT id, project_id, title, content FROM project_notes
		 WHERE kind = 'log' AND source = 'codex' AND content LIKE '%<environment_context>%'`)
	if err != nil {
		return err
	}
	type legacyRow struct {
		id        int64
		projectID int64
		title     string
		content   string
	}
	var found []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.projectID, &r.title, &r.content); err != nil {
			rows.Close()
			return err
		}
		found = append(found, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, r := range found {
		newContent, contentChanged := v35CleanFirstPromptSection(r.content)
		newTitle := r.title
		if v35JunkTitle(r.title) {
			raw, _ := v35FirstPromptSection(r.content)
			newTitle = v35RenameTitle(tx, r.id, r.projectID, r.title, v35StripLeadingEnvelopes(raw))
		}
		if !contentChanged && newTitle == r.title {
			continue
		}
		if _, err := tx.Exec(
			"UPDATE project_notes SET title = ?, content = ? WHERE id = ?",
			newTitle, newContent, r.id,
		); err != nil {
			return fmt.Errorf("v35: rewrite note %d: %w", r.id, err)
		}
	}
	return tx.Commit()
}

// v35JunkTitle reports whether a log-note title is one of the boilerplate
// shapes the pre-strip importer wrote. Scoped to kind='log' source='codex'
// rows by the caller, so a genuine knowledge note that quotes an envelope in
// its title can never match.
func v35JunkTitle(title string) bool {
	return strings.HasPrefix(title, "<environment_context>") ||
		strings.Contains(title, "AGENTS.md instructions")
}

// v35FirstPromptSection returns the raw text of the "## 首次指令" section
// body (trimmed), and whether the section exists at all.
func v35FirstPromptSection(content string) (string, bool) {
	const marker = "## 首次指令"
	i := v35LineStartIndex(content, marker)
	if i < 0 {
		return "", false
	}
	start := i + len(marker)
	end := len(content)
	if idx := strings.Index(content[start:], "\n## "); idx >= 0 {
		end = start + idx
	}
	return strings.TrimSpace(content[start:end]), true
}

// v35CleanFirstPromptSection rewrites the "## 首次指令" section of a legacy
// log body, peeling the leading envelope chain off it; when nothing readable
// remains the whole section is dropped. Returns the rewritten body and
// whether it changed. Bodies without the section (current-formula notes) are
// returned untouched.
func v35CleanFirstPromptSection(content string) (string, bool) {
	const marker = "## 首次指令"
	i := v35LineStartIndex(content, marker)
	if i < 0 {
		return content, false
	}
	start := i + len(marker)
	end := len(content)
	if idx := strings.Index(content[start:], "\n## "); idx >= 0 {
		end = start + idx
	}
	raw := strings.TrimSpace(content[start:end])
	stripped := v35StripLeadingEnvelopes(raw)
	rest := strings.TrimLeft(content[end:], "\n")
	head := strings.TrimRight(content[:i], "\n")
	var out string
	switch {
	case stripped == "":
		// The whole first message was boilerplate (the envelope-only shape).
		// Keep the provenance preamble and the other sections; the junk
		// section goes.
		out = head
		if rest != "" {
			out += "\n\n" + rest
		}
	case stripped == raw:
		return content, false // nothing to peel: leave the body alone
	default:
		out = "## 首次指令\n\n" + stripped
		if head != "" {
			out = head + "\n\n" + out
		}
		if rest != "" {
			out += "\n\n" + rest
		}
	}
	return out, out != content
}

// v35LineStartIndex finds needle at a line start (position 0 or right after
// a newline), so a "## 首次指令" quoted inside body text cannot match.
func v35LineStartIndex(s, needle string) int {
	for from := 0; ; {
		rel := strings.Index(s[from:], needle)
		if rel < 0 {
			return -1
		}
		i := from + rel
		if i == 0 || s[i-1] == '\n' {
			return i
		}
		from = i + 1
	}
}

// v35StripLeadingEnvelopes peels the injected envelope chain off the start of
// a message: <tag>…</tag> blocks plus "# AGENTS.md instructions …" headings,
// in any order. An unclosed envelope is left alone — stripping half of it
// would fabricate text. Same contract as codex.stripBoilerplate, duplicated
// because internal/db cannot import internal/importers (the dependency runs
// the other way); the two must stay behaviourally identical, and both sides'
// tests pin the mixed-chain and truncation cases.
func v35StripLeadingEnvelopes(s string) string {
	for {
		if loc := v35AgentsMdHeadingRe.FindStringIndex(s); loc != nil && loc[0] == 0 {
			s = s[loc[1]:]
			continue
		}
		m := v35LeadingTagOpenRe.FindStringSubmatch(s)
		if m == nil {
			break
		}
		closeTag := "</" + m[1] + ">"
		i := strings.Index(s, closeTag)
		if i < 0 {
			break
		}
		s = s[i+len(closeTag):]
	}
	return strings.TrimSpace(s)
}

// v35AgentsMdHeadingRe / v35LeadingTagOpenRe — verbatim copies of the codex
// importer's regexes (see the stripBoilerplate docs there for why RE2 needs
// the closing tag located by name in code).
var (
	v35AgentsMdHeadingRe = regexp.MustCompile(`(?m)^#\s*AGENTS\.md instructions[^\n]*\n?`)
	v35LeadingTagOpenRe  = regexp.MustCompile(`\A\s*<([a-zA-Z_]+)>`)
)

// v35RenameTitle builds the cleaned title for one junk-titled row: the
// current formula's shape (cleaned first-prompt snippet + the old title's id
// suffix), falling back to "Codex 会话 · <suffix>", with "#N" variants when a
// candidate is already taken by another row in the same project. Returns the
// old title unchanged when every candidate is taken — renaming must never
// merge two rows into one name.
func v35RenameTitle(tx *sql.Tx, selfID, projectID int64, oldTitle, strippedPrompt string) string {
	suffix := ""
	if i := strings.LastIndex(oldTitle, " · "); i >= 0 {
		suffix = strings.TrimSpace(oldTitle[i+len(" · "):])
	}
	fallback := "Codex 会话"
	if suffix != "" {
		fallback = "Codex 会话 · " + suffix
	}
	candidates := make([]string, 0, 10)
	if snip := v35TitleSnippet(strippedPrompt); snip != "" && suffix != "" {
		candidates = append(candidates, snip+" · "+suffix)
	}
	candidates = append(candidates, fallback)
	for n := 2; n <= 9; n++ {
		candidates = append(candidates, fmt.Sprintf("%s #%d", fallback, n))
	}
	taken := func(title string) bool {
		var n int
		if err := tx.QueryRow(
			"SELECT COUNT(*) FROM project_notes WHERE project_id = ? AND source = 'codex' AND title = ? AND id <> ?",
			projectID, title, selfID,
		).Scan(&n); err != nil {
			return true // fail closed: keep the old title rather than risk a merge
		}
		return n > 0
	}
	for _, c := range candidates {
		if !taken(c) {
			return c
		}
	}
	return oldTitle
}

// v35TitleSnippet extracts the first line of a cleaned prompt, clamped to the
// same 60-rune budget the current title formula uses, with the same ellipsis
// on truncation. A line that still opens with "<" is a truncated (unclosed)
// envelope — no readable snippet can come from it.
func v35TitleSnippet(stripped string) string {
	line := strings.TrimSpace(strings.SplitN(stripped, "\n", 2)[0])
	if line == "" || strings.HasPrefix(line, "<") {
		return ""
	}
	r := []rune(line)
	if len(r) > 60 {
		return strings.TrimSpace(string(r[:60])) + "…"
	}
	return line
}
