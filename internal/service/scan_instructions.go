package service

// scan_instructions.go — writes the ADR-0043 instruction block on the moment a
// project comes under management, instead of waiting for a click.
//
// Why this is not the same decision as "the setup dialog writes into my files".
// That dialog is the user wiring ONE project on purpose. This is the other end:
// a scan is what makes a directory a project, and a project whose agent never
// received the block starts every session blind — the exact shape the
// 2026-11-10 audit measured (handoff feature idle for 15 days, first cause: no
// project had the block). Per-agent registration cannot close that gap either:
// there are now a dozen clients, several with no documented config path, and
// every one of them reads AGENTS.md. So the block IS the registration surface,
// and it is written for every collected project, every agent at once.
//
// The block is also the version carrier: upsert replaces a stale block in
// place, so a block written by an older release gets refreshed on the next
// scan and the instruction text cannot fossilise in hundreds of repositories.
//
// Boundaries kept from the one-click path (they are not weakened by being
// automatic):
//   - scan-time containers, the synthetic default row and missing directories
//     are skipped, because there is no project directory to instruct
//     (refusalForProject);
//   - only the marked block is touched — anything outside the markers is the
//     user's content and is never reformatted;
//   - a per-file failure is counted, not fatal: a read-only AGENTS.md must not
//     fail a scan that otherwise succeeded.
//
// "agent_instructions_auto=0" turns the automatic write off entirely. Unset
// means ON: the failure mode of the block is one file in git status, the
// failure mode of its absence is a memory layer nobody writes to.

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"

	"repotory/internal/agentinit"
	"repotory/internal/db"
)

// agentInstructionsAutoKey is the config key that disables the automatic write.
const agentInstructionsAutoKey = "agent_instructions_auto"

// agentInstructionsAutoEnabled reads the gate. Unset (or any value other than
// "0") means enabled — see the file comment for why the safe default is ON
// here, which is the opposite of the transcript-reading gates.
func (s *Service) agentInstructionsAutoEnabled() bool {
	v, err := db.GetConfig(s.db, agentInstructionsAutoKey)
	return err != nil || v != "0"
}

// instructionsNeedUpdate reports whether a directory's instruction files are
// missing the current block, carry an older one, or do not exist yet.
//
// Compared against the full rendered block rather than the begin marker: the
// marker answers "did Cinder ever write here", which goes stale the moment the
// text changes, and a stale block teaches the previous protocol.
func instructionsNeedUpdate(dir string) bool {
	found := false
	want := agentinit.InstructionsBlock()
	for _, rel := range agentinit.InstructionFiles {
		raw, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			continue
		}
		found = true
		if !strings.Contains(string(raw), want) {
			return true
		}
	}
	return !found
}

// installInstructionsForProject tops up ONE collected project's instruction
// files and classifies the outcome. Shared by the automatic scan-time path and
// the explicit refresh command so "current" means the same thing in both: the
// full rendered block is present, not just a begin marker from an old release.
//
// Outcomes: "written", "unchanged", "skipped" (no writable directory), "failed".
func (s *Service) installInstructionsForProject(id int64) (outcome, note string) {
	project, err := db.GetProjectByID(s.db, id)
	if err != nil {
		return "failed", err.Error()
	}
	if refusalForProject(project) != AgentSetupOK {
		return "skipped", ""
	}
	dir := strings.TrimSpace(project.RootPath)
	if dir == "" {
		return "skipped", ""
	}
	// An unmounted volume is not a failure: the next scan with it back mounts
	// and tops it up. Same classification for a container or synthetic row.
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "skipped", ""
	}
	if !instructionsNeedUpdate(dir) {
		return "unchanged", ""
	}
	report, err := agentinit.Register(agentinit.Options{
		TargetDir:        dir,
		InstructionsOnly: true,
		WithInstructions: true,
	})
	if err != nil {
		return "failed", err.Error()
	}
	for _, f := range report.Instructions {
		if f.Status == agentinit.StatusFailed {
			return "failed", f.Path + ": " + f.Note
		}
	}
	return "written", ""
}

// autoInstallAgentInstructions tops up every collected project that is missing
// the block. Returns how many projects were written and how many failed.
//
// It runs after the scan transaction commits, so a project that was just
// marked collected is already in the id list and gets the block in the same
// run — the user does not have to scan twice.
func (s *Service) autoInstallAgentInstructions(ids []int64) (written, failed int) {
	if !s.agentInstructionsAutoEnabled() {
		return 0, 0
	}
	for _, id := range ids {
		outcome, note := s.installInstructionsForProject(id)
		switch outcome {
		case "written":
			written++
		case "failed":
			log.Printf("agent instructions auto-install: project %d: %s", id, note)
			failed++
		}
	}
	return written, failed
}

// AgentInstructionsRefreshReport is the result of an explicit refresh across
// every collected project. Counts are mutually exclusive: Total ==
// Written + Unchanged + Skipped + Failed.
type AgentInstructionsRefreshReport struct {
	Total     int `json:"total"`
	Written   int `json:"written"`
	Unchanged int `json:"unchanged"`
	Skipped   int `json:"skipped"`
	Failed    int `json:"failed"`
}

// RefreshAllAgentInstructions re-writes the managed block in every collected
// project that is missing it or still carries a stale one. It is the explicit
// twin of the automatic scan-time write — for a store the desktop never
// opened, a block frozen by an old release, or a user who turned the automatic
// gate off and now wants a one-shot catch-up.
//
// Like `project-pages`, running this command IS the intent: it deliberately
// ignores agent_instructions_auto, so the switch governs background automation
// only and can never silently cancel an action the user just asked for.
// Per-project failures are counted, not fatal — one read-only AGENTS.md must
// not abort the other projects.
func (s *Service) RefreshAllAgentInstructions() AgentInstructionsRefreshReport {
	var out AgentInstructionsRefreshReport
	ids, err := db.GetCollectedProjectIDs(context.Background(), s.db)
	if err != nil {
		log.Printf("agent instructions refresh: %v", err)
		return out
	}
	out.Total = len(ids)
	for _, id := range ids {
		outcome, note := s.installInstructionsForProject(id)
		switch outcome {
		case "written":
			out.Written++
		case "unchanged":
			out.Unchanged++
		case "skipped":
			out.Skipped++
		case "failed":
			out.Failed++
			log.Printf("agent instructions refresh: project %d: %s", id, note)
		}
	}
	return out
}
