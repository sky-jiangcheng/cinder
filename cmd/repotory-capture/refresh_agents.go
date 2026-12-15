package main

import (
	"flag"
	"fmt"
	"os"

	"repotory/internal/db"
	"repotory/internal/platform"
	"repotory/internal/service"
)

// runRefreshAgents is the explicit, one-shot top-up of the ADR-0043 block in
// every collected project (ADR-0081). The automatic path only sees projects in
// the current scan; a store the desktop never opened, a block frozen by an old
// release, or a user who disabled the automatic gate all need a catch-all.
//
// Like project-pages it opens the database read-only and calls no model: the
// only writes are the managed blocks in the users' project directories. It is
// deliberately NOT gated by agent_instructions_auto — running the command IS
// the intent. A per-project failure is reported in the counts and makes the
// command exit 1, but never aborts the other projects.
func runRefreshAgents(args []string) int {
	fs := flag.NewFlagSet("repotory-capture refresh-agents", flag.ExitOnError)
	dbPath := fs.String("db", "", "database path (default: the app's DB)")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	path := *dbPath
	if path == "" {
		path = platform.GetDbPath()
	}
	database, err := db.OpenReadOnly(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "repotory-capture: refresh-agents: %v\n", err)
		return 1
	}
	defer database.Close()

	rep := service.New(database, "refresh-agents").RefreshAllAgentInstructions()
	fmt.Printf("refresh-agents: %d collected project(s): %d updated, %d current, %d skipped, %d failed\n",
		rep.Total, rep.Written, rep.Unchanged, rep.Skipped, rep.Failed)
	if rep.Failed > 0 {
		return 1
	}
	return 0
}
