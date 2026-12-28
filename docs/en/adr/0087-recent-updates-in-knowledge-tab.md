# ADR-0087: Move "Recently updated" out of the context rail into the Knowledge tab's Pages view

- **Status**: Accepted (2026-12-28)
- **Date**: 2026-12-28
- **Related**: ADR-0032 (approved wiki page visibility), ADR-0034 (context rail), ADR-0038 (knowledge tab and first-screen reachability), ADR-0084 (no redundant main-surface chrome)

## Background

The right-hand ContextRail showed "Recently updated" — the newest approved knowledge pages (`browseWikiPages(focusProjectId, 6)`, opening `/wiki/:id`) — alongside "Pending review". On 2026-12-28 the owner asked to remove it from the rail and evaluate where it belongs in the main surface.

Reading the code established two facts:

1. **It was a narrow mirror of a main-surface view.** The Knowledge tab's "Pages" view (`WikiPagesView`) calls `browseWikiPages(scope, 100)`; `BrowseWikiPages` is already approved-only and newest-first, and opens the same `/wiki/:id`. It additionally offers search, a project scope, kind badges, snippets, scope badges and a result count.
2. **The rail's shape fought the content's meaning.** In a 248–300px column the titles wrap over two or three lines with dates tucked underneath, reading like a flat text list. The rail's job is "waiting for my decision (pending review) + what this conversation cited"; a browsable list of already-approved pages belongs to a reading/navigation surface.

Other main-surface candidates were rejected: the dashboard's "Sessions" tab holds handoff records, and stacking an unrelated time stream beside it is exactly what ADR-0039 ruled out; the home page is a full-page console (ADR-0085) where a static list dilutes the input; the Inbox is "things you must decide", the opposite of approved pages; a project detail page is scoped to one project, not the whole library.

## Decision

1. **Home for "Recently updated" = Knowledge tab → "Pages" view.** No new block, no duplicated data source, no route change. The view's count bar now spells out the ordering — "Recently updated approved pages · {{count}}" (zh: "最近更新的已批准知识页 · {{count}} 张"), and "{{count}} approved knowledge pages, newest first" in English — so the browse state reads as the full version of the former rail list. The bar is hidden while searching, so the wording never misleads.
2. **ContextRail drops the whole `recent` block** (its `browseWikiPages` call, `recent` state, `data-kind='recent'` styling, and three now-unused `shell.recent*` i18n keys). What remains is the persistent "Pending review" block plus the console's current-answer evidence cards. The rail returns to "context, not a navigation surface".
3. **Focus-following rules stay intact**: route `/project/:id` first, conversation focus second, refetch on every settled answer and route change — still governing the pending queue and its scope badge, never reverting to a static mount-time snapshot.

## Consequences

- Approved pages now have exactly one authoritative list in the main surface; the 5-row rail mirror is gone.
- Cost: discovering recent changes moves from "glance at the rail" to "open the Knowledge tab". The folded handle and the sidebar's `updateDot` still signal pending review; no new badge is added for approved pages, so the rail does not become a navigation surface again.
- `ContextRail.test.tsx` drops the `browseWikiPages` mock and pins "pending stays, recent is gone" plus `data-kind` not containing `recent`; all routing/conversation focus guards remain.
- Backend bindings, MCP surface, `CoreVersion`, i18n key parity and the database schema are unchanged.
