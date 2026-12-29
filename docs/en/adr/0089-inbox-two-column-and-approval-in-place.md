# ADR-0089: Give the Inbox the Settings two-column structure, absorb Review, remove the rail popover

- **Status**: Accepted (2026-12-29)
- **Date**: 2026-12-29
- **Related**: ADR-0088 (bottom-of-rail unified entry, whose popover form this closes), ADR-0034 (three-column shell), ADR-0084 (no redundant main-surface chrome)

## Background

ADR-0088 collected Settings / Review / Code Review into a two-column popover at the foot of the left rail, where the old language switch used to be. Looking at the running app, the user pointed out that the popover was itself one layer of unnecessary interaction: Settings already uses a "vertical list on the left, content on the right" structure, so Review and Code Review belong in existing pages rather than in a second copy of that structure. The user then refined the direction: **reshape the Inbox into the Settings page structure**, absorb the popover's Review entry there, and **restructure Inbox todos so they no longer navigate to the dashboard's project detail**.

## Decision

1. **Remove the bottom-of-rail popover**: the rail foot is a single direct `/settings` "Settings" link (carrying the merged update / review alert dots). `SYSTEM_ENTRIES` remains solely as data for `entryForPath` top-bar titles; the primary nav stays four items (Home / Inbox / Dashboard / Knowledge).
2. **Keep language switching in Settings → Appearance** (ADR-0088 decision 1 unchanged).
3. **Absorb Review into the Inbox**: `/inbox` adopts the same two-column layout as `/settings` — a sticky 196px vertical list on the left (Open todos / Review, plus a separated "More" group: Merge suggestions, Failed jobs, Code review) and the selected queue on the right.
   - The **Review** tab shows the pending knowledge pages in place with Approve / Reject actions, plus an "Open full review" link to `/review`. Merge suggestions, failed jobs and code review keep deep links to their full surfaces.
   - The **Open todos** tab lists todo items themselves grouped by project (`ListTodos`), checked off in place via `ToggleTodo`; the `/project/:id?tab=todos` detour is gone.
4. **Keep the Code Review link in the Settings left list** (per the previous instruction), with its unread dot; Settings no longer duplicates the Review entry.

## Consequences

- Zero popovers or secondary menus on the rail; "what needs my decision" is handled on one page, with neither todos nor approvals routing through the dashboard's project detail.
- No backend changes: every read/write reuses existing desktop bindings (`GetTodoCounts`, `ListTodos`, `ToggleTodo`, `ListPendingWikiPages`, `ApproveWikiPage`, `RejectWikiPage`, `reviewNotifyCount`); the MCP surface and CoreVersion are untouched.
- Old deep links `/review`, `/code-review`, `/settings?tab=*` keep working, and `entryForPath` still resolves top-bar titles.
