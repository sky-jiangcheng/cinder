# ADR-0094: Skill branch-plan approval card, manifest and report allowlist (S2 #8-#10)

- **Status**: Accepted (2026-12-29)
- **Date**: 2026-12-29
- **Related**: [ADR-0093](0093-skill-restricted-execution.md), [ADR-0092](0092-skill-import-stage1.md), [2026-12-29 Skill import roadmap](../product/2026-12-29-skill-import-roadmap.md), ADR-0079 (tool boundary), ADR-0090 (seven-section settings IA)

## Context

ADR-0093 lets Cinder run `scripts/branch_plan.py` under control, but the skill's "unskippable user confirmation" was not enforced in data or permissions: the model could still call later scripts, and branch differences plus approved versions had no persistent record. If the model hand-wrote `manifest.json` or report files, provenance would be unverifiable, real secrets could leak, and historical reports could be overwritten.

## Decision

1. **Approval card (schema v38, S2 #8)**: add `skill_plans` where `plan_json` stores the verbatim `branch_plan.py` output (single source of truth) and `decision_json` stores only the human decision, so two copies of the plan never drift. `SkillPreparePlan` runs only the fixed `scripts/branch_plan.py`, validates `status=awaiting_user_confirmation`, `network_accessed=false`, a 64-char `workbook_sha256` and all repository row fields, then writes one `pending` card. `SkillConfirmPlan` requires an explicit `approved_branch` for every repository, a confirmation summary and a save mode; `ack_differences=true` is required whenever target/actual branches differ or a branch is missing. Each card can be decided once; a new review requires a new card.
2. **Service-layer execution gate**: for a package carrying `scripts/branch_plan.py`, `SkillRunScript` allows only that read-only planner until the **latest** card is `approved`, then unlocks other `scripts/*.py`. A new `pending` card re-locks the package, matching the skill's "cross-round reviews re-confirm" rule. `skillBodyBlock` also tells the model not to run git or source review before confirmation. Packages without `branch_plan.py` are unaffected.
3. **Server-generated manifest (S2 #9)**: `SkillWriteReport` accepts only approved cards and derives workbook path/hash, `branch_plan_sha256`, confirmation summary, per-repo origin URL / listed branches / approved branch / full commit SHA and time / pull result / workspace status / patch hash / review path, plus generation time and report file hashes. Missing dynamic repo facts are recorded as `unknown` with `repo_facts_complete=false`, never invented; the model never hand-writes `manifest.json`. Controlled git fact collection belongs to S3; this stage takes the approved card plus optional `repoFactsJSON`.
4. **Report allowlist and redaction (S2 #10)**: only `index.html`, `findings.json`, `coverage.csv` and `manifest.json` may be written, into `<dataDir>/skill-reports/<project>/<YYYYMMDD-HHMMSS-n>/`. `os.Mkdir` plus `O_EXCL` guarantee a fresh directory every time. `skillRedactSecrets` redacts private key blocks, Bearer tokens, key/value credentials, database URL passwords and cloud access key IDs while keeping their location and type. `index.html` is HTML-escaped and rendered from the exact redacted `findings.json`, so machine detail and human view cannot diverge.
5. **Binding surface**: add `PrepareSkillPlan` / `ListSkillPlans` / `ConfirmSkillPlan` / `WriteSkillReport`, all `SurfaceDesktopOnly`; the three writes are registered in `bindingWrites` under the RPC write gate. No new MCP tools and no `CoreVersion` change. Settings → Memory & integrations → Skill packages gains the approval card form and report panel without growing ADR-0090's seven-section IA.

## Consequences

- Positive: the skill's confirmation requirement is enforced by data and code rather than prompt text alone; branch differences, approved branches and report versions are all traceable; reports are redacted and historical directories cannot be overwritten.
- Cost: schema moves from v37 to v38, so a running older desktop must restart to apply the migration. Approval cards and report generation are driven from Settings for now; the conversation's internal tools tell the model to send the user there for confirmation.
- Explicitly out of scope (S3): controlled `git Fetch/Checkout`, cross-repo coverage progress and resume, inbox integration for review reports. Never touch the business worktree; `reset --hard` / `clean -fd` remain forbidden.
