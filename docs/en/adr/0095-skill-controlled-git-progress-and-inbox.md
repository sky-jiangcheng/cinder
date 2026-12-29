# ADR-0095: Controlled skill git updates, cross-repo progress and inbox handoff (S3 #11-#13)

- **Status**: Accepted (2026-12-29)
- **Date**: 2026-12-29
- **Related**: [ADR-0094](0094-skill-plan-approval-and-report.md), [ADR-0093](0093-skill-restricted-execution.md), [ADR-0091](0091-inbox-unified-queues.md), [2026-12-29 Skill import roadmap](../product/2026-12-29-skill-import-roadmap.md)

## Context

ADR-0094 gates skill script execution and report writing behind an approval card, but repository-level dynamic facts are still passed in by hand (leaving `unknown` in `manifest.json`), large cross-repository reviews have no persisted progress or resume, and finished reports have no single place to hand off follow-up work.

## Decision

1. **Controlled git primitives (schema v39, S3 #11)**: `internal/core/git.Provider` gains `ControlledFetch` / `ControlledCheckout`. Branch names pass `git check-ref-format --branch`; commands exec `git` with an argument slice (no shell) strictly inside the approved card's `local_path`. `Fetch` pulls only the approved branch from `origin` into `refs/remotes/origin/<branch>` (`--no-tags`, no `--force`, no prune); `Checkout` refuses a dirty `git status --porcelain` working tree and never runs `reset --hard`, `clean` or `checkout -f`, nor falls back to `master/main` on failure. The service-level config key `skill_git_updates` is default OFF (only `"1"` enables it), and only the `approved_branch` recorded for that repository in `decision_json.branches` is accepted. Every attempt is appended to `skill_git_updates`; failures mark `skill_plan_repos.update_status` as `blocked` with the reason recorded.
2. **Cross-repo progress and resume (S3 #12)**: `skill_plan_repos` keyed by `(plan_id, repo)` holds each repository's current `review_status` (`pending/in_progress/reviewed/blocked`), `update_status`, `commit_sha` and note; default rows are filled from the approved card's repository list so the coverage matrix always shows every repo. `SkillSetProgress` / `SkillResumePlan` only read/write this table; the resume summary lists remaining repos, approved branches and blocked items without running git or source review. Once any progress exists, `SkillWriteReport` derives `coverage.csv` solely from `skill_plan_repos` with CSV formula escaping, renders the coverage matrix into `index.html` from the same rows, and stops accepting a competing hand-written coverage source.
3. **Inbox handoff (S3 #13)**: `SkillSendReportToInbox` works only on an approved card whose report has been written, and calls the existing `CreateTodo` / `HasTodoWithTitle` to write `project_todos` with a title carrying the card id, project and report directory name; a repeat call is a no-op. No duplicate inbox write logic (ADR-0091 single ownership).
4. **Bindings**: eight new bindings — `SkillGitUpdatesEnabled`, `SetSkillGitUpdatesEnabled`, `RunSkillControlledUpdate`, `ListSkillGitUpdates`, `ListSkillProgress`, `SetSkillProgress`, `ResumeSkillPlan`, `SendSkillReportToInbox` — all `SurfaceDesktopOnly`, with the four writes in `bindingWrites`. No MCP tools and no `CoreVersion` change. Settings gains the default-off master switch, per-repo fetch/checkout buttons, a progress table, resume summary and an inbox filing action.

## Consequences

- Positive: controlled git requires global opt-in plus card approval plus that repo's approved branch; local edits and branch history are never overwritten; coverage and resume share one source of truth; finished reports can be filed into the unified inbox queue.
- Cost: schema moves from v38 to v39, so a running desktop must restart to migrate; controlled updates only handle approved branches on `origin`, relying on the local git environment for SSH credentials.
- Explicitly out of scope: automated batch review, stashing or merging local changes, and exposing any git write capability to MCP or model tool surfaces.
