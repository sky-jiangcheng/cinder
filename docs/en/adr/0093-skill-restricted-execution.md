# ADR-0093: Restricted skill script execution and settings management (S2)

- **Status**: Accepted (2026-12-29)
- **Date**: 2026-12-29
- **Related**: [ADR-0092](0092-skill-import-stage1.md), [2026-12-29 Skill import roadmap](../product/2026-12-29-skill-import-roadmap.md), ADR-0079 (code-reading tool boundary), ADR-0090 (seven-section settings IA)

## Context

S1 safely imports and progressively loads standard Agent Skill packages such as `codex-security-review`, but executes nothing: `scripts/branch_plan.py` can only be read as text, so it cannot produce the branch plan and workbook SHA256. The real zip also exposed two import-compatibility gaps: `SKILL.md` sits at the archive root rather than under one wrapper directory, and macOS Finder adds `__MACOSX/` plus `._*` AppleDouble resources. S2 therefore opens **restricted, default-off, per-package, fully audited** script execution so the skill can complete the first step of "read plan → human confirmation → review → report", and expands the settings Skill packages section into a full management panel.

## Decision

1. **Real-world zip compatibility**: skip `__MACOSX/` and `._*` entries and accept both a single `<name>/SKILL.md` wrapper directory and a flat root `SKILL.md`, using frontmatter `name` as the single package identity. All S1 guards remain: zip-slip, absolute paths, backslashes, symlinks, multiple real top-level directories, extension allowlist, file count and size limits, staged atomic replacement and SHA256 recording.
2. **Per-skill script opt-in (schema v37)**: `skills` gains `allow_scripts INTEGER NOT NULL DEFAULT 0`, plus a `skill_runs` audit table. Import and upgrade never flip it; the user grants it in Settings after a confirmation dialog, and revoking or disabling takes effect immediately.
3. **Confinement**: `SkillRunScript` only runs `scripts/*.py` inside an enabled, opted-in package. It calls `exec.CommandContext("python3", <absPath>, args...)` with no shell and cwd locked to the package root, a minimal environment (`PATH`, `LANG`, `LC_ALL`; no AI API keys or proxy credentials), a 60s timeout, 256 KiB cap per output stream, and argument count/length bounds. Non-exit errors and timeouts return an explicit error; a script's own non-zero exit is returned with its stdout/stderr so models and users can see the blocking reason.
4. **Audit every run**: `skill_runs` records skill, script, JSON args, exit code, output excerpt (≤4 KiB), duration and source (`conversation` / `settings`) for every actual invocation; Settings shows the most recent rows.
5. **Tool surface and prompt rewriting**: add the service-internal tool `skill_run_script` (never in MCP; no `CoreVersion` bump) and rewrite relative `scripts/*.py` links in `SKILL.md` to "package path + run with skill_run_script", advising against shell python commands. New bindings `SetSkillScriptsAllowed` / `ListSkillFiles` / `RunSkillScript` / `ListSkillRuns` are all `SurfaceDesktopOnly`; permission and run are in `bindingWrites` under the RPC write gate.
6. **Settings management**: the "Skill packages" section under "Settings → Memory & integrations" now covers import, enable/disable, script permission toggle, package file browser, a restricted script runner (script picker + arguments + output) and the execution audit, without growing ADR-0090's seven-section IA. `codex-security-review`'s `branch_plan.py` runs directly and yields repository rows, workbook SHA256 and branch differences.

## Consequences

- Positive: the real `codex-security-review.zip` imports without manual repackaging; after opt-in Cinder actually runs `branch_plan.py`, with a visible, revocable, audited management surface in Settings.
- Cost: schema moves from v36 to v37, so a running older desktop must restart to apply the migration. Execution stays Python-stdlib/no-shell; git updates and report orchestration wait for S3.
- Explicitly out of scope: `ConfirmSkillPlan` approval card, `manifest.json` generation, report-path allowlist, controlled git Fetch/Checkout (S3). Never touch the business worktree; `reset --hard` / `clean -fd` remain forbidden.
