# ADR-0092: Import external Skill packages on the desktop (S1 import & load, zero execution)

- **Status**: Accepted (2026-12-29)
- **Date**: 2026-12-29
- **Related**: [2026-12-29 Skill import roadmap](../product/2026-12-29-skill-import-roadmap.md), ADR-0079 (code-reading tool boundary), ADR-0049 (frozen identifier layer), ADR-0090 (seven-section Settings IA)

## Background

Standard Agent Skill packages such as `codex-security-review` (`SKILL.md` YAML frontmatter + body + relative `scripts/` and `references/`) need to be imported into Cinder so Cinder itself can run their methodology rather than distributing them to other agents. The roadmap splits this into S1 (import & load), S2 (restricted scripts + confirmation gate), and S3 (controlled git updates & orchestration). S1 must land with **zero execution permissions**: safe unpacking, file listing, on-demand reading of references, and prompt injection into the conversation — never running package scripts or touching the user's business worktree.

## Decision

1. **Metadata in SQLite, assets on disk**: schema v36 adds `skills(name PK, description, version, sha256, enabled, created_at, updated_at)`; assets unpack to `<dataDir>/skills/<name>/`. The data directory keeps the frozen identifier `repotory` (ADR-0049) instead of creating a new `Cinder` directory, so existing user data never migrates. Re-import upgrades by name while preserving `enabled` and `created_at`.
2. **Unpack boundary in the Go service**: the desktop injects a `Picker` (following `WithEmitter` / `WithOpener`, so `internal/app` never imports the Wails runtime) that calls `runtime.OpenFileDialog` to choose a zip. Reject absolute paths, `..`, backslashes, symlinks, multiple top-level directories, non-allowlisted extensions (`.md/.py/.json/.yaml/.csv/.html/.txt`), >300 files, >20 MiB compressed / >50 MiB unpacked; the `SKILL.md` frontmatter `name` must match the top-level directory, and the whole zip's SHA256 is recorded. Unpack into a staging directory and atomically replace, rolling back on upgrade failure.
3. **Bindings & permission surface**: `ImportSkillZip` / `ListSkills` / `ToggleSkill` / `UninstallSkill` are one-to-three-line delegations to `internal/service`, registered as `SurfaceDesktopOnly` in `surface.go` (importing is a human decision; S1 exposes no script execution). **No MCP tools added, no `CoreVersion` bump.**
4. **Progressive injection**: `evidenceMessagesWithPrefetch` always includes a compact catalog of enabled packages' `name + description` (never hundreds of lines of SKILL.md in every prompt). Only when the conversation's "Select skill" chip selects a package is its `SKILL.md` injected into the system message, with relative markdown links rewritten into "package path + read with skill_read_file" instructions. Selection travels via `skill_name` on `StartAskStream` / `/api/ai/ask-stream` rather than server-side global state.
5. **Read-only tools are service-internal**: `skill_list_files` / `skill_read_file` register on `aitools.Registry` (confined to the package root, ≤256 KiB per file, enabled packages only) and never enter the MCP tool surface (ADR-0079). The settings entry lives under "Memory & integrations", keeping ADR-0090's seven-section structure intact.

## Consequences

- Positive: imports are traceable, upgradeable and removable; the conversation can follow a selected skill's methodology and read `references/` on demand without executing scripts.
- Cost: schema moves from v35 to v36, so a running older desktop must restart to apply the migration; uninstall deletes the package's files on disk.
- Explicitly out of scope: S2's `skill_run_script` / confirmation gate and S3's controlled git updates and report writing wait for a real zip and per-capability opt-in. Never `reset --hard` / `clean -fd`, and never edit business source during review.
