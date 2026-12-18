package service

import (
	"strings"
	"testing"

	"repotory/internal/db"
)

// The session log timeline is a READER over kind=log notes across every
// project. These tests pin what makes it readable and what keeps it honest:
// ordering, the source badge, and — the load-bearing part — the excerpt
// selection, which must never preview the provenance preamble or the
// injected envelope chain the legacy importer shipped.

func seedSessionLog(t *testing.T, svc *Service, projectID int64, title, content, source string) *db.Note {
	t.Helper()
	note, err := db.CreateNoteEx(svc.db, projectID, title, content, source, "log", source)
	if err != nil {
		t.Fatalf("seed session log: %v", err)
	}
	return note
}

func TestListSessionLogTimelineSpansProjectsNewestFirst(t *testing.T) {
	svc, _ := setupService(t)
	pidA := seedProject(t, svc.db, "Alpha", "/code/alpha")
	pidB := seedProject(t, svc.db, "Beta", "/code/beta")

	seedSessionLog(t, svc, pidA, "较早的会话", "旧内容。", "codex")
	seedSessionLog(t, svc, pidB, "较新的会话", "新内容。", "opencode")
	// A knowledge note must never appear on the log timeline.
	if _, err := db.CreateNoteEx(svc.db, pidA, "普通笔记", "这不是会话日志。", "", "knowledge", "manual"); err != nil {
		t.Fatalf("seed plain note: %v", err)
	}

	out := svc.ListSessionLogTimeline(0)
	if len(out) != 2 {
		t.Fatalf("timeline has %d entries, want the 2 logs only: %+v", len(out), out)
	}
	if out[0].Title != "较新的会话" {
		t.Errorf("newest first violated: got %q first", out[0].Title)
	}
	if out[0].ProjectName != "Beta" || out[1].ProjectName != "Alpha" {
		t.Errorf("project names missing: %+v", out)
	}
	if out[0].Source != "opencode" || out[1].Source != "codex" {
		t.Errorf("source badge missing: %+v", out)
	}
}

// The excerpt must be the prompt, not the scaffolding: a legacy codex body
// opens with the provenance header, metadata preamble and an injected
// <environment_context> chain ahead of the real instruction.
func TestSessionLogExcerptPrefersStrippedPrompt(t *testing.T) {
	body := "> 由 Cinder 从 Codex 会话记录自动导入（source: codex）\n\n" +
		"**工作目录**：`/code/x`\n\n**日期**：2026-03-19\n\n" +
		"## 首次指令\n\n" +
		"<environment_context>\n  <cwd>/code/x</cwd>\n</environment_context>\n" +
		"给 BookStore 的 /signals 接口补一个前端 DTO。\n\n" +
		"## 最近回复\n\n先把字段列出来。\n"
	got := sessionLogExcerpt(body)
	if strings.Contains(got, "environment_context") {
		t.Errorf("excerpt leaked the envelope: %q", got)
	}
	if strings.Contains(got, "工作目录") || strings.Contains(got, "由 Cinder") {
		t.Errorf("excerpt leaked the preamble: %q", got)
	}
	if !strings.HasPrefix(got, "给 BookStore") {
		t.Errorf("excerpt is not the prompt: %q", got)
	}
}

// An envelope-only first message (the shape that produced the junk titles)
// has no prompt to preview — fall through to the reply section.
func TestSessionLogExcerptFallsBackToReplyWhenPromptIsEnvelopeOnly(t *testing.T) {
	body := "> 由 Repotory 从 Codex 会话记录自动导入（source: codex）\n\n" +
		"**工作目录**：`/code/x`\n\n**日期**：2026-03-19\n\n" +
		"## 首次指令\n\n" +
		"<environment_context>\n  <cwd>/code/x</cwd>\n</environment_context>\n\n" +
		"## 最近回复\n\nRepo reconnaissance for /code/x:\n\n1. Top-level structure\n"
	got := sessionLogExcerpt(body)
	if strings.Contains(got, "environment_context") {
		t.Errorf("excerpt leaked the envelope: %q", got)
	}
	if !strings.HasPrefix(got, "Repo reconnaissance") {
		t.Errorf("excerpt did not fall back to the reply: %q", got)
	}
}

// CodeBuddy's renderer names its sections 首条提问/末条回复; the excerpt
// picker must know both vocabularies.
func TestSessionLogExcerptReadsCodeBuddySectionNames(t *testing.T) {
	body := "> 由 Cinder 从 CodeBuddy 会话记录自动导入（source: codebuddy）\n\n" +
		"**工作目录**：`/code/y`\n\n" +
		"## 首条提问\n\n修一下滚动跟随。\n\n" +
		"## 末条回复\n\n已修复。\n"
	if got := sessionLogExcerpt(body); !strings.HasPrefix(got, "修一下滚动跟随") {
		t.Errorf("excerpt missed the codebuddy prompt section: %q", got)
	}
}

// A body of unknown shape still previews something (the whole-body fold),
// never comes back empty.
func TestSessionLogExcerptFallsBackToWholeBody(t *testing.T) {
	if got := sessionLogExcerpt("没有段落结构的正文。"); got != "没有段落结构的正文。" {
		t.Errorf("whole-body fallback broken: %q", got)
	}
}

func TestListSessionLogTimelineCapsLimit(t *testing.T) {
	svc, _ := setupService(t)
	pid := seedProject(t, svc.db, "Alpha", "/code/alpha")
	seedSessionLog(t, svc, pid, "唯一会话", "内容。", "cursor")

	// An absurd limit is clamped, not obeyed; zero takes the default window.
	if out := svc.ListSessionLogTimeline(999999); len(out) != 1 {
		t.Fatalf("clamped timeline lost its only entry: %d", len(out))
	}
	if out := svc.ListSessionLogTimeline(0); len(out) != 1 {
		t.Fatalf("default-limit timeline broken: %d", len(out))
	}
}
