# ADR-0099: Declarative skill manifest and generic approval / progress model (removing single-package hardcoding)

- Status: Accepted (2026-12-29)
- Related: ADR-0092 / 0093 / 0094 / 0095 / 0098, ADR-0079 (tool surface)

## Context

ADR-0092~0098 were built around one sample package, `codex-security-review`, and its workflow semantics leaked into the generic backend skeleton:

- **Gate entry identified by filename**: the service walks package files and treats the presence of `scripts/branch_plan.py` as "this package needs an approval gate"; the gate rule, prompt and tool description all hardcode that script name.
- **Plan inputs and output are fixed**: `SkillPreparePlan` hardcodes the `workbook / workspace / project` arguments and validates the output JSON for `status=awaiting_user_confirmation`, `network_accessed`, `workbook_sha256`, `repositories[]` and its full field set (`repo/local_path/target_branch/listed_actual_branch/branch_difference/branch_missing/git_exists`).
- **DB columns fix sample semantics**: `skill_plans` has dedicated `workbook / workbook_sha256` columns; `skill_plan_repos` stores `review_status / update_status / commit_sha` keyed by `(plan_id, repo)`; `skill_git_updates` stores `repo / branch / action(fetch|checkout)`.
- **UI and copy are branch-bound**: the approval form is drawn as "repository × approved branch × difference acknowledgement"; the progress table is a cross-repo coverage matrix; i18n and model prompts carry the sample words `branch_plan.py`, "branch list", "approved branch".

The result: a second skill that does not read an xlsx, does not touch git, or emits a different shape cannot reuse this chain; another same-name convention would have to be added. The skeleton is locked to the first sample. This ADR separates the generic mechanism from per-package business semantics.

## Decision

1. **Declarative capability manifest (frontmatter, standard practice)**: the `SKILL.md` frontmatter gains an optional `cinder` key alongside the existing `name / description / version`, holding an inline JSON string parsed by the standard library (`encoding/json`) into a strongly typed `SkillManifest`. No third-party YAML dependency; the existing hand-written frontmatter scanner is kept. Absent `cinder` = no gate, no external action, default progress stages, default four-file report set.

   ```yaml
   ---
   name: codex-security-review
   description: ...
   version: 1.0.0
   cinder: '{"gate":{"entry_script":"scripts/branch_plan.py","inputs":[{"key":"workbook","label":"Branch workbook","type":"file","required":true},{"key":"workspace","label":"Workspace root","type":"dir","required":true},{"key":"project","label":"Project","type":"text","required":true}],"plan_fields":["status","network_accessed","repositories"]},"external":"git","progress":{"item_label":"Repository","stages":["pending","in_progress","reviewed","blocked"]},"report":{"files":["index.html","findings.json","coverage.csv","manifest.json"]}}'
   ---
   ```

   - `gate.entry_script`: read-only precheck script relative to the package root; a package without a `gate` declaration has no approval gate.
   - `gate.inputs`: precheck argument declaration (`file / dir / text`); the generic layer collects inputs and renders the form from this, with no hardcoded key names.
   - `gate.plan_fields`: existence-only validation; sample field shapes and values are no longer enforced.
   - `external`: declared controlled external action (currently only `"git"`); absent means no external-action panel or binding.
   - `progress.item_label / stages`: progress item label and status set.
   - `report.files`: report write allowlist; defaults to the four files when absent.

2. **Generic approval gate (new table `skill_approvals`, replacing `skill_plans`)**: generic state machine `pending → approved / rejected`; a card is decided once; a new task round creates a fresh card.
   - `inputs_json`: precheck inputs (generic key-values; no `workbook` dedicated column).
   - `plan_json`: precheck script verbatim output snapshot; `plan_sha256` stores the snapshot hash.
   - `decision_json`: the human decision (schema-driven generic JSON object).
   - `report_dir`: bound report directory. The `workbook / workbook_sha256` dedicated columns are gone.

3. **Generic progress items (new table `skill_approval_items`, replacing `skill_plan_repos`)**: primary key `(approval_id, item_key)` with `status / detail / payload_json / updated_at`. An item is not assumed to be a repository — it can be a repo, file, entry or any work unit; the status set comes from `progress.stages`, defaulting to `pending / in_progress / reviewed / blocked`. Sample facts such as `commit_sha` move into `payload_json`.

4. **External-action audit (new table `skill_external_audits`, replacing `skill_git_updates`)**: `provider` (currently only `"git"`), `item_key`, `action`, `target`, `status / detail / created_at`. Git is one external provider; its repo/branch semantics stay in the provider layer, not the generic table.

5. **Service layer de-hardcoding**:
   - Gate detection reads `manifest.gate.entry_script`; it no longer scans for a filename. Packages without a declared gate run after script authorization.
   - Plan validation only requires: parseable JSON, declared `plan_fields` present, no network reported; sample repo field shapes are not enforced.
   - Approval decision, progress items and report file list are manifest-driven; `repositories / branches / target_branch` stay as data inside a plan_json, not fixed service-layer structures.

6. **Safety guardrails (kept in full, not loosened by generalization)**: scripts default off, per-package opt-in, `exec.Command` direct with no shell, minimal environment without API keys, 60s timeout and output caps, full audit; the model cannot self-approve the human gate; report allowlist, secret redaction, server-derived manifest, timestamped non-overwriting directories; controlled git still needs global opt-in + single-card approval + single-target approval, hard-rejects a dirty worktree, and forbids `reset --hard / clean / -f`; failures never roll back to master/main.

7. **Migration and compatibility**: schema v41 creates the three new tables; the old v38/v39 tables currently hold no business rows locally and in legacy DBs (`skill_plans / skill_plan_repos / skill_git_updates` are all 0 rows), so no row backfill is performed; old tables are retained, not `DROP`ped (reversible; to be cleaned in a later version after rollback is no longer expected).

8. **Bindings and tool surface**: bindings are renamed to generic names (`PrepareSkillApproval / ListSkillApprovals / ConfirmSkillApproval` etc.), with the frontend in sync; all stay `SurfaceDesktopOnly`, no new MCP tool, no `CoreVersion` bump.

## Consequences

- Positive: gate entry, inputs, output validation, progress items and report artifacts are all package-declared; a second differently shaped skill integrates without adding another same-name convention to the generic skeleton; sample business words leave generic code, DB structure, types and copy.
- Cost: schema advances to v41; the frontmatter gains a `cinder` JSON key; old packages without it degrade to "no gate + defaults"; the service layer and frontend need one generalization pass.
- Explicitly out of scope: no third-party YAML parser; no git write capability to MCP or model self-approval; no automatic batch review or automatic stash/merge of local changes.

## Phased rollout

- **P1**: `SkillManifest` parsing + new DB tables + v41 migration (old tables retained).
- **P2**: service-layer generalization (gate / approval / progress / report / external provider) + unit tests.
- **P3**: frontend form, progress and report panels, types, endpoints, i18n, model prompt generalization + frontend tests.
- **P4**: go test, frontend test/build/lint, gate scripts green; update ADR index and roadmap; end-to-end regression against the real `codex-security-review` package (completed 2026-12-29: the real script snapshot lives in testdata; both the undeclared no-gate degradation path and the declared full gate flow pass the service layer).

## Transitional leftovers (post-P3 state)

The generic skeleton and single-package semantics are split apart in backend types, DB structure, method names, JSON fields and visible copy. The two items below still follow the current sample's shape; they are replaced by manifest-declared paths once a second differently shaped sample appears, and are not abstracted in this pass:

- The frontend form still collects the current package's fixed three inputs; the progress table and report panel do not yet read `progress.item_label / stages` or `report.files` declarations. The panel's `PlanRepo / PlanData` remain transitional types for the sample `plan_json`.
- The backend `planItemKeys / gitApprovedTarget` still read from `plan_json`'s `repositories[]` and the decision's `branches` (falling back to `targets`); these keys are treated as data inside a given plan_json, not promoted to fixed service-layer structures.
