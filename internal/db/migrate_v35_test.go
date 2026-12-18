package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// v35 repairs the session-log rows the pre-2026-10-21 codex importer wrote:
// envelope bodies ("## 首次指令" carrying the <environment_context> sandbox
// tree) and the junk titles ("<environment_context> · <id8>" / "# AGENTS.md
// instructions … · <id8>") that came from titling the raw first message.
// The test runs the migration the way production does — seed, stamp the
// version back to 34, reopen — and asserts the shapes that matter: the
// envelope section is peeled or dropped, the title becomes the current
// formula's shape from the cleaned prompt, non-target rows stay untouched,
// and a second open changes nothing (idempotent by predicate).
func TestInitDB_V35CleansLegacySessionLogs(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")

	database, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB (fresh): %v", err)
	}
	pid := createTestProject(t, database, "v35-logs")

	// Legacy shape 1: envelope-only first message — the row whose TITLE is
	// the envelope and whose prompt section has nothing readable behind it.
	envOnly := "> 由 Repotory 从 Codex 会话记录自动导入（source: codex）\n\n" +
		"**工作目录**：`/code/x`\n\n**日期**：2026-03-19\n\n" +
		"## 首次指令\n\n<environment_context>\n  <cwd>/code/x</cwd>\n</environment_context>\n\n" +
		"## 最近回复\n\n真实的回复。\n"
	envOnlyID := mustSeed(t, database, pid, "<environment_context> · 019d052e", envOnly)

	// Legacy shape 2: envelope chained ahead of a real prompt — the row the
	// current formula would have titled from the prompt line.
	prompted := "> 由 Repotory 从 Codex 会话记录自动导入（source: codex）\n\n" +
		"**工作目录**：`/code/y`\n\n**日期**：2026-03-19\n\n" +
		"## 首次指令\n\n<environment_context>\n  <cwd>/code/y</cwd>\n</environment_context>\n" +
		"给 BookStore 的 /signals 接口补一个前端 DTO。\n\n" +
		"## 最近回复\n\n好的。\n"
	promptedID := mustSeed(t, database, pid, "<environment_context> · 019f7f28", prompted)

	// Legacy shape 3: AGENTS.md snapshot title — the chain order the live
	// rows carry: heading first, then <INSTRUCTIONS>, then the environment
	// envelope, then (maybe) the prompt.
	agents := "> 由 Repotory 从 Codex 会话记录自动导入（source: codex）\n\n" +
		"**工作目录**：`/code/z`\n\n**日期**：2026-03-19\n\n" +
		"## 首次指令\n\n# AGENTS.md instructions for /code/z\n\n" +
		"<INSTRUCTIONS>\n总是用中文回复。\n</INSTRUCTIONS>\n" +
		"<environment_context>\n  <cwd>/code/z</cwd>\n</environment_context>\n\n" +
		"请帮我跑一遍测试。\n\n" +
		"## 最近回复\n\n跑了。\n"
	agentsID := mustSeed(t, database, pid, "# AGENTS.md instructions for /code/z · 019d3772", agents)

	// A current-formula row and a knowledge-kind row must both survive
	// untouched, whatever their content mentions.
	cleanContent := "> 由 Cinder 从 Codex 会话记录自动导入（source: codex）\n\n**工作目录**：`/w`\n\n## 首次指令\n\n干净的正文。\n"
	cleanID := mustSeed(t, database, pid, "already fine · abcd1234", cleanContent)
	knowledgeContent := "正文里引用了一段 <environment_context> 仅供参考。"
	knowledgeID := mustSeedKind(t, database, pid, "知识笔记", knowledgeContent, "knowledge")

	if err := writeSchemaVersion(database, 34); err != nil {
		t.Fatalf("stamp v34: %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	database, err = InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB (upgrade): %v", err)
	}
	defer database.Close()

	snapshot := map[int64][2]string{}
	read := func(id int64) (string, string) {
		var title, content string
		if err := database.QueryRow("SELECT title, content FROM project_notes WHERE id = ?", id).Scan(&title, &content); err != nil {
			t.Fatalf("read note %d: %v", id, err)
		}
		snapshot[id] = [2]string{title, content}
		return title, content
	}

	// Shape 1: section dropped entirely, title falls back to the id suffix.
	title, content := read(envOnlyID)
	if title != "Codex 会话 · 019d052e" {
		t.Errorf("envelope-only title = %q, want %q", title, "Codex 会话 · 019d052e")
	}
	if strings.Contains(content, "environment_context") || strings.Contains(content, "首次指令") {
		t.Errorf("envelope-only body kept boilerplate: %q", content)
	}
	if !strings.Contains(content, "## 最近回复\n\n真实的回复。") {
		t.Errorf("envelope-only body lost its reply section: %q", content)
	}

	// Shape 2: prompt survives, envelope peeled, title becomes the formula's
	// shape (prompt snippet + the OLD suffix, so a future re-import's
	// legacy-candidate lookup still finds this row).
	title, content = read(promptedID)
	if title != "给 BookStore 的 /signals 接口补一个前端 DTO。 · 019f7f28" {
		t.Errorf("prompted title = %q", title)
	}
	if strings.Contains(content, "environment_context") {
		t.Errorf("prompted body kept the envelope: %q", content)
	}
	if !strings.Contains(content, "## 首次指令\n\n给 BookStore 的 /signals 接口补一个前端 DTO。") {
		t.Errorf("prompted body lost its prompt: %q", content)
	}

	// Shape 3: heading + instruction block peeled, prompt kept, renamed.
	title, content = read(agentsID)
	if title != "请帮我跑一遍测试。 · 019d3772" {
		t.Errorf("agents title = %q", title)
	}
	if strings.Contains(content, "AGENTS.md instructions") || strings.Contains(content, "INSTRUCTIONS") {
		t.Errorf("agents body kept the instruction chain: %q", content)
	}
	if !strings.Contains(content, "请帮我跑一遍测试。") {
		t.Errorf("agents body lost its prompt: %q", content)
	}

	// Non-target rows byte-identical to their seeds (compared against the
	// seeded variables, not re-typed literals — full-width/half-width
	// confusables are invisible to the eye).
	if _, c := read(cleanID); c != cleanContent {
		t.Errorf("clean row was touched: %q", c)
	}
	if _, c := read(knowledgeID); c != knowledgeContent {
		t.Errorf("knowledge row was touched: %q", c)
	}

	// Idempotent: reopen again and nothing moves. (The scan predicate no
	// longer matches — no codex log row still carries the envelope.)
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	database, err = InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB (idempotence): %v", err)
	}
	defer database.Close()
	for id, want := range snapshot {
		var title, content string
		if err := database.QueryRow("SELECT title, content FROM project_notes WHERE id = ?", id).Scan(&title, &content); err != nil {
			t.Fatalf("re-read note %d: %v", id, err)
		}
		if title != want[0] || content != want[1] {
			t.Errorf("second pass moved note %d:\n  title %q -> %q\n  content changed: %v", id, want[0], title, content != want[1])
		}
	}

	// FTS follows the rewrite: the envelope token no longer matches the
	// repaired log rows, so search stops surfacing the boilerplate. (The
	// knowledge decoy still matches — it quotes the envelope on purpose, and
	// quoting is not carrying.)
	hits, err := SearchNotes(t.Context(), database, "environment_context")
	if err != nil {
		t.Fatalf("fts search: %v", err)
	}
	for _, h := range hits {
		if h.Kind == "log" {
			t.Errorf("fts still returns a log row for the envelope token: %d %q", h.ID, h.Title)
		}
	}
}

func mustSeed(t *testing.T, d *sql.DB, pid int64, title, content string) int64 {
	t.Helper()
	return mustSeedKind(t, d, pid, title, content, "log")
}

func mustSeedKind(t *testing.T, d *sql.DB, pid int64, title, content, kind string) int64 {
	t.Helper()
	n, err := CreateNoteEx(d, pid, title, content, "codex", kind, "codex")
	if err != nil {
		t.Fatalf("seed %q: %v", title, err)
	}
	return n.ID
}
