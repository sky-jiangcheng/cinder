# ADR-0096: Skill management console and scheduled idle cleanup

- Status: Accepted (2026-12-29)
- Related: ADR-0092 / 0093 / 0094 / 0095, `docs/product/2026-12-29-skill-import-roadmap.md`

## Context

S1–S3 delivered skill zip import, restricted script execution, approval cards and controlled git orchestration, but the Settings "Skill packages" section still stacked import, four flat action buttons per package, path inputs, approval fields, progress rows and report textareas into one block. Path inputs were squeezed to ~130px inside a `flex-wrap` row with no file/folder picker; uninstall had no confirmation; there was no filtering, bulk maintenance or way to clean up unused packages. The management surface itself became the bottleneck.

## Decision

1. **Layout and operability**
   - All form fields use a labelled two-column grid (`minmax(260px, 1fr)`, single column on narrow screens); never pack multiple inputs and buttons into one row.
   - Workbook and workspace path fields gain native "Browse…" buttons via `PickPath`; the `Picker` interface extends to `(title, filter, pattern, dir)`.
   - The approval repository table sits in a horizontally scrollable container; report textareas have visible labels; the approval/report block is collapsible and placed after the package list and cleanup policy.
   - Destructive actions (individual uninstall, bulk cleanup, script permission grant, policy cleanup) require explicit confirmation; uninstall/cleanup buttons are visually distinguished.

2. **Management console (list and maintenance)**
   - Each row shows name, version, enabled and script-permission state, SHA256 prefix and last-used time; supports search, status filter, select-all and per-row checkboxes.
   - Bulk enable / disable / revoke script permission / cleanup via `SkillBulkAction`, capped at 100 packages per batch.

3. **Optional scheduled idle cleanup (OFF by default)**
   - Schema v40: `skills.last_used_at` (updated on `skillBodyBlock` selection and `SkillRunScript`) plus the `skill_cleanup_log` audit table.
   - Config key `skill_cleanup_policy` (JSON; defaults to `{"enabled":false,"idle_days":30,"only_disabled":true,"interval_hours":24,"whitelist":[]}`). When enabled, an hourly ticker runs at most once per `interval_hours`; whitelist and disabled-only rules both apply.
   - `PreviewSkillCleanup` is read-only and works while the switch is off so users can inspect the blast radius first. Cleanup moves package directories to `<dataDir>/skills-trash/<timestamp>/<name>`, then deletes metadata and writes an audit row — **never hard-deletes**. Users can restore manually from trash.
   - The scheduled switch is never enabled implicitly by importing a package or approving a plan.

4. **Surface**
   - Seven new `SurfaceDesktopOnly` bindings (`PickPath`, `GetSkillCleanupPolicy`, `SetSkillCleanupPolicy`, `PreviewSkillCleanup`, `CleanupUnusedSkills`, `SkillBulkAction`, `ListSkillCleanupLog`); three write operations registered in `bindingWrites`. MCP tool surface and `CoreVersion` unchanged.

## Consequences

- Settings opens on the package list and maintenance controls; approval/report work is opt-in via expansion, and paths no longer need manual transcription.
- Automatic cleanup keeps the same safe posture as S2/S3: default OFF, whitelist, local trash and full audit; accidental removals are recoverable from `skills-trash`.
- Schema advances to v40; older clients refuse to write to an upgraded live DB, so keep a backup before upgrading.
