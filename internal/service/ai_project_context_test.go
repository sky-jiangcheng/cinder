package service

import (
	"strings"
	"testing"

	"repotory/internal/db"
)

// aiProjectBaseContext is the background the model reads when a question does
// not prefetch stats: it must carry its own freshness, or a stale mined cache
// gets read as current state (the same hallucination shape Warden shipped).
// These tests pin the labels the model will actually see.

func TestLastScannedLabelDistinguishesNeverScanned(t *testing.T) {
	var none *string
	if got := lastScannedLabel(none); got != "never scanned" {
		t.Errorf("nil stamp: got %q, want %q", got, "never scanned")
	}
	blank := "   "
	if got := lastScannedLabel(&blank); got != "never scanned" {
		t.Errorf("blank stamp: got %q, want %q", got, "never scanned")
	}
	stamped := "2026-10-07T09:00:00Z"
	if got := lastScannedLabel(&stamped); got != stamped {
		t.Errorf("stamped: got %q, want %q", got, stamped)
	}
}

func TestRenderRepoMetaIsEmptyForAnEmptyCache(t *testing.T) {
	// "[]" / "{}" are the on-disk empty markers, not real data: an all-empty
	// cache renders nothing and consumes no slot of the meta cap.
	empty := &db.RepoMeta{
		TechStack: "[]", Languages: "{}", TopContributors: "[]",
	}
	if got := renderRepoMeta(empty); got != "" {
		t.Errorf("empty cache: got %q, want \"\"", got)
	}
}

func TestRenderRepoMetaStampsTheCacheAge(t *testing.T) {
	meta := &db.RepoMeta{
		TechStack:       `["Go"]`,
		Languages:       `{"go":80}`,
		TopContributors: `[{"name":"jiangcheng","commits":42}]`,
		UpdatedAt:       "2026-10-07",
	}
	got := renderRepoMeta(meta)
	for _, want := range []string{
		"Mined cache (as of 2026-10-07):",
		"Tech stack: [\"Go\"]",
		"Languages: {\"go\":80}",
		"Top contributors: [{\"name\":\"jiangcheng\",\"commits\":42}]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered meta missing %q:\n%s", want, got)
		}
	}
}

func TestAiProjectBaseContextAttachesMetaToEveryRepo(t *testing.T) {
	svc, _ := setupService(t)
	database := svc.db

	pid := seedProject(t, database, "Sample", "/code/sample")
	repoA := seedRepo(t, database, "/code/sample", pid)
	repoB := seedRepo(t, database, "/code/sample/web", pid)

	// Meta lives on repo B only: the pre-fix code read repos[0] and repo B's
	// question ran bare. Now every listed repository carries its own block.
	if err := db.UpsertRepoMeta(database, repoB, `["React"]`, "", `{"ts":90}`, `[]`, `[{"name":"team","commits":5}]`, `[]`); err != nil {
		t.Fatal(err)
	}
	// Only repo A has been scanned; repo B's stamp stays null.
	if err := db.UpdateRepositoryLastScanned(database, repoA); err != nil {
		t.Fatal(err)
	}

	got := svc.aiProjectBaseContext(pid)

	// The second repository's cache must appear in the context.
	for _, want := range []string{
		"/code/sample/web",
		"Tech stack: [\"React\"]",
		"Mined cache (as of",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("context missing %q:\n%s", want, got)
		}
	}
	// The unscanned repository must read as "never scanned", not "no data".
	if !strings.Contains(got, "/code/sample (last scanned: 20") || !strings.Contains(got, "never scanned") {
		t.Errorf("scan stamps missing:\n%s", got)
	}
	// Repo A's cached block must not have displaced repo B's; both are listed
	// but only B has data, so B's tech stack is the one that shows.
	if strings.Count(got, "Repositories (") != 1 {
		t.Errorf("repo list rendered more than once:\n%s", got)
	}
	// Contract: the cache must be labeled a snapshot, never a live reading.
	if !strings.Contains(got, "Mined caches below are snapshots") {
		t.Errorf("cache snapshot contract missing:\n%s", got)
	}
}
