# ADR-0081: One action to refresh Agent instruction blocks across every collected project

- **Status**: Accepted (2026-12-14)
- **Date**: 2026-12-14
- **Related**: ADR-0043 (instruction block protocol), ADR-0058 (single-writer contract), ADR-0069 (project-pages as the precedent for an explicit projection ignoring a kill switch), ADR-0080 (same-day JetBrains patch apply)

## Background

ADR-0043 makes Cinder write a managed block into `AGENTS.md` / `CLAUDE.md` for every collected project after each scan, with the current protocol version carried inside the block. Two write paths exist:

- **Automatic on scan** (`autoInstallAgentInstructions`): only touches projects collected by that scan; setting `agent_instructions_auto=0` stops it entirely.
- **One project at a time** (`InstallAgentInstructions` plus the per-project dashboard banner): a desktop action scoped to a single project.

Two real scenarios exposed the gap: ① a database restored onto a machine whose desktop app has never opened it triggers no scan, hence no write; ② blocks written by an older version go stale after a protocol upgrade, but are only replaced when that project is rescanned — which users who set `agent_instructions_auto=0` have deliberately switched off. What is missing is not write capability but **an explicit convergence action covering all collected projects**.

## Decision

Add `RefreshAllAgentInstructions()` at the service layer. It walks every project from `GetCollectedProjectIDs`, fills in or replaces the managed block, and returns mutually exclusive, exhaustive counts (`total` / `written` / `unchanged` / `skipped` / `failed`). Two entry points share this one method:

| Entry | Form | Use |
|---|---|---|
| `cinder-capture refresh-agents` | CLI subcommand, opens the database **read-only**, calls no model, does not touch the capture gate | Scripting / no GUI / convergence after a restore |
| Desktop dashboard **Update agent files** button | Binding `RefreshAllAgentInstructions` + toast reporting the four counts; daily use; results speak in plain language, not a bare "success" | Everyday convergence |

### 1. Explicit action is not bound by the automatic switch

`agent_instructions_auto=0` governs background automation; it must not cancel an action the user just initiated. This is exactly analogous to ADR-0069's `project-pages`, which also ignores the `pages_projection` kill switch — running the command *is* the intent. A regression test pins this down: `refresh-agents` still writes with the switch off.

### 2. Single-project logic exists once

`installInstructionsForProject(id)` is extracted from `autoInstallAgentInstructions` and returns one of four states: `written` / `unchanged` / `skipped` / `failed`. The automatic and explicit paths call the same function, so "current" is decided the same way: **compare the fully rendered block text**, not just the begin marker. A marker can answer "was it written"; it cannot answer "is it the current protocol".

### 3. Write boundaries are not widened

- Target projects must be `collected=TRUE` and pass `refusalForProject` (containers and synthetic default rows excluded);
- a missing directory (unmounted volume) counts as `skipped`, not `failed` — when the volume returns, the next convergence picks it up;
- only bytes inside the marker region are touched; text outside the markers belongs to the user and is never reordered;
- a single project failure is counted and logged, never aborts the rest; `failed>0` makes the CLI exit 1.

### 4. No new MCP tool, no `CoreVersion` change

Writing instruction files that agents themselves read is a setup-level action, the same class as `InstallAgentInstructions`, only wider in scope. Under ADR-0058's single-writer contract and the existing `bindingSurfaces` judgement, `RefreshAllAgentInstructions` is marked `SurfaceDesktopOnly` and included in `bindingWrites`; agents cannot use MCP to rewrite the instructions they will read later. The CLI is the terminal-side counterpart and needs no MCP surface.

## Consequences

- **Positive**: users restoring a backup, switching machines, or disabling automatic writes now have one command to converge every project; automatic and explicit paths share the same "is it current" test, so the two paths cannot drift apart.
- **Cost**: one CLI subcommand, one desktop binding and one frontend button. `GetCollectedProjectIDs` bounds the number of writes: a linear stat/write loop (two files each, no model calls) when there are many projects.
- **Unchanged**: database schema, `CoreVersion`, MCP tool face, and the default value and semantics of `agent_instructions_auto`.
