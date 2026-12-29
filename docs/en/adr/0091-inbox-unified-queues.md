# ADR-0091: Move all todos into the Inbox and make merge / failed-job / code-review queues in place

- **Status**: Accepted (2026-12-29)
- **Date**: 2026-12-29
- **Related**: ADR-0089 (Inbox two-column structure and inline review), ADR-0090 (Settings consolidation), ADR-0019 (merge suggestions), ADR-0053 (code review report)

## Background

After ADR-0089 brought todos and approvals into the Inbox, three duplicates remained: (1) the dashboard's project detail still had its `todos` tab and `TodoSection`; (2) the Inbox's "More" links for merge suggestions, failed jobs and code review alerts still jumped to `/review?view=merge`, `/review?view=jobs` and `/code-review`, with `/review`'s background-jobs view using a different horizontal tab strip and large-card layout; (3) todo evidence links from Home, the context rail and knowledge hits still pointed at `/project/:id?tab=todos`.

## Decision

1. **Todos belong to the Inbox alone**: remove the `todos` tab and `TodoSection` (plus its CSS) from `ProjectDetail`; give the Inbox's todos tab full CRUD (create with project picker, toggle, reorder, two-click delete) and `?project=<id>` focus. Old `/project/:id?tab=todos` deep links redirect to `/inbox?tab=todos&project=<id>`; todo evidence links in Home, the rail and knowledge hits are updated.
2. **Five in-place tabs, no jumps**: the Inbox's left list fixes "Open todos / Review / Merge suggestions / Failed jobs / Code review alerts", each with its count. Merge (two-click adopt / local ignore), failed jobs (retry / cancel) and review findings (grouped by file, severity filter) are rendered in place in the same two-column structure as todos and approvals.
3. **Full workflows stay as deep links**: `/review` (page scope, error pages, community summary) and `/code-review` remain; each Inbox tab offers a single "Open full…" link. Every action reuses the existing `api/client` endpoints — one source of truth.

## Consequences

- The Inbox becomes the single place for "what needs me now", with five visually consistent queues; project detail drops to three tabs (overview / commits / notes).
- Backend, MCP, schema and CoreVersion are unchanged; one UI component (`TodoSection`) is removed and frontend tests cover in-place CRUD and all five tabs.
