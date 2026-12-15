package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"repotory/internal/db"
)

// refresh-agents is the explicit catch-all: it must reach a collected project
// in a store the desktop never opened, ignore agent_instructions_auto=0, and
// fail cleanly when there is no database.

func seedRefreshAgentsDB(t *testing.T, root string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "capture.db")
	database, err := db.InitDB(path)
	if err != nil {
		t.Fatalf("init db: %v", err)
	}
	tx, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := db.SyncProjectTx(tx, "demo", root, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.MarkProjectCollectedTx(tx, pid); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.SetConfig(database, "agent_instructions_auto", "0"); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRefreshAgentsWritesBlockDespiteTheGate(t *testing.T) {
	dir := t.TempDir()
	path := seedRefreshAgentsDB(t, dir)
	if code := run([]string{"refresh-agents", "-db", path}); code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("AGENTS.md not written: %v", err)
	}
	if !strings.Contains(string(raw), "repotory_handoff") {
		t.Errorf("block missing from AGENTS.md:\n%s", raw)
	}
}

func TestRefreshAgentsMissingDatabaseFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no-such.db")
	if code := run([]string{"refresh-agents", "-db", path}); code != 1 {
		t.Errorf("exit code %d, want 1 for a missing database", code)
	}
}
