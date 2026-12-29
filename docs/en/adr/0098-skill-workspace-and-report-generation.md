# ADR-0098: Skill workspace, report generation tools and context compression for the console

- Status: Accepted (2026-12-29)
- Related: ADR-0079 / 0092 / 0093 / 0094 / 0095 / 0097, `docs/product/2026-12-29-skill-import-roadmap.md`

## Context

When `codex-security-review` was selected in the console for the most recent skill task, the model kept pouring text into the chat window but never produced the `index.html` / `findings.json` / `coverage.csv` / `manifest.json` that SKILL.md §6 requires. Investigation found four missing base capabilities stacked together:

1. **No file generation**: the conversation model's tool surface only had stats, code reading and read-only skill tools (`query_daily_stats`, `grep_code`, `read_source_file`, `list_repo_files`, `skill_list_files`, `skill_read_file`, `skill_run_script`), with nothing that writes a file. The skill demands four report files, so the model could only narrate them in chat.
2. **Report and approval tools existed only in Settings**: `SkillPreparePlan` / `SkillWriteReport` are desktop-only bindings (ADR-0094). In chat the model could neither create an approval card nor call report generation; the gate told it to "confirm in Settings", leaving it with only prose to emit.
3. **No information compression**: tool results entered the message list verbatim (`skill_read_file` up to 256 KiB per call), the tool loop was capped at 8 rounds and 5 minutes. A real review either overflowed the context or hit the round cap and triggered the forced text-only final round — the model dumped everything it had into the chat.
4. **Cross-turn state lived only in chat text**: earlier answers were clipped to 1600 runes and there were no persistent working files, so intermediate conclusions were lost or recomputed.

## Decision

1. **Skill workspace (schema unchanged)**: add `<dataDir>/skill-workspaces/<skill>/` as the model-writable directory with three service-internal tools (not on the MCP surface):
   - `skill_write_file`: write/append a text file; relative paths only, any `..` segment and drive letters rejected, depth ≤ 4, extension allowlist `.md/.json/.csv/.html/.txt/.log/.yaml`, ≤ 256 KiB per file, ≤ 8 MiB and ≤ 200 files per workspace, atomic temp-file + rename; removed when the skill is uninstalled.
   - `skill_read_workspace_file`: line-windowed read-back (default 400 lines, max 2000) so compressed notes can be recalled across rounds and turns.
   - `skill_list_workspace_files`: list workspace files with sizes.
   - The existing `skill_read_file` gains `offset/limit` line-window arguments so large references can be paged instead of truncated.
   - Successful writes join this ask's artifact list (see 5).

2. **Report generation tool `skill_write_report`**: takes a `findings` object plus optional `coverage_csv` / `repo_facts` / `plan_id`; without `plan_id` it resolves the skill's newest approval card and **still requires that card to be `approved`** (ADR-0094's human gate is preserved — the model cannot self-approve, and a `pending` card is refused with a hint to confirm in Settings → Skills). Writing reuses `SkillWriteReport` entirely: four-file allowlist, secret redaction, server-derived `manifest.json` from the approved card, HTML rendered from the same findings JSON, fresh timestamped directories never overwriting history. Reports land in `<dataDir>/skill-reports/<project>/<timestamp>/`, replacing the hard-coded default output path in SKILL.md.

3. **Plan-card tool `skill_prepare_plan`**: lets the chat run the read-only `scripts/branch_plan.py` with `workbook / workspace / project` and create a `pending` card, returning the card id and parsed plan for the model to present; it never fetches, checks out or approves. Confirmation remains a human action in Settings.

4. **Context compression (`internal/aitools` loop)**:
   - A tool result above `MaxToolResultBytes = 12 KiB` is compressed to "first 8 KiB + last 4 KiB + explicit marker (total bytes, middle omitted, narrow the request or save to the workspace)", cut on UTF-8 rune boundaries.
   - Once tool results in one message list exceed `MaxToolContextBytes = 48 KiB`, every result except the two newest is reduced to a ~1 KiB head with a marker; the model can re-run the tool or read the workspace file.
   - `MaxRounds` moves from 8 to 12: a skill task ("read references → inspect sources → save notes → write report") needs more steps, and compression keeps the extra rounds' context cost flat.
   - `skillBodyBlock` appends `skillWorkspaceGuide`, and `toolHeader` adds one line telling the model that long text belongs in files and oversized results are compressed automatically; the final answer is a summary plus file paths.

5. **Artifact plumbing and UI**: `EvidenceAnswer` gains `Artifacts` (`kind: file|report` with `skill / path / dir / files / bytes`); the Wails stream `done` event and the HTTP SSE `done` frame carry `artifacts`; the console renders a "Generated files" list under the answer (workspace file + directory; report directory + four file names). Tool-step rows gain zh/en names and icons for the skill tools.

## Consequences

- Positive: with a skill selected, the model can compress long material into workspace files, generate the four report files as SKILL.md describes, and point to them in its answer; the "text but no report" gap closes; large results no longer grow the context without bound; reports keep redaction, allowlist and the human approval gate.
- Cost: the `internal/aitools` request body (tool definitions) changes, so the golden fixture is regenerated; results over the cap lose their middle, costing an extra narrow re-request when detail is needed.
- Explicitly out of scope: no shell or arbitrary-path filesystem write access; the manual approval card is not relaxed; schema, desktop bindings, the MCP tool surface and `CoreVersion` are unchanged (new tools are service-internal only).
