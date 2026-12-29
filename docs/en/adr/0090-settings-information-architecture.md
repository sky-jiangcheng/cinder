# ADR-0090: Consolidate the Settings information architecture into seven uniformly named sections

- **Status**: Accepted (2026-12-29)
- **Date**: 2026-12-29
- **Related**: ADR-0084 (no redundant main-surface chrome), ADR-0088 (language switching in Settings), ADR-0089 (Inbox two-column structure and removal of the rail popover)

## Background

Settings used to show nine vertical tabs (Scan roots, Code standards, Authors, Appearance, Plugins, AI, Daily review, Actions, Updates) plus the isolated "Code review" link left at the bottom by ADR-0089. A screenshot of the running app showed two problems: the lone Code review link below a divider had a different shape from the settings forms above it and felt out of place, and the naming mixed verb-object / generic labels ("Scan Roots", "Authors", "Actions") with bare nouns ("AI", "Plugins"). Three short pages that all configure Git statistics (134 + 74 + 55 lines) each took a top-level slot, making the list needlessly long.

## Decision

1. **Merge three short pages into "Repositories & stats"**: Scan roots + Code standards + Authors. Together they define what is counted and under whose identity; they remain separated by three subheadings with zero changes to their components.
2. **Standardise on four-character-style noun phrases and converge to seven sections**:

   | Old | New | Contents |
   |---|---|---|
   | Scan roots + Code standards + Authors | Repositories & stats | Scan roots, daily line goal, scan depth, commit author |
   | Appearance | Appearance & language | Palette, light/dark, density, interface language |
   | Plugins | Memory & integrations | Knowledge sources, global-memory targets, session capture |
   | AI | Model & search | Chat endpoint, semantic search, wiki compile and model-check gates |
   | Daily review | Automated review | Daily commit-risk review + code review report entry |
   | Actions | Maintenance | Full rescan, historical memory import |
   | Updates | Updates | Check for a new version, download the installer |

3. **Code review is no longer dangling**: `/code-review` is a report reader, not a settings form. It becomes an "Open code review report" link card (with its unread dot) inside the Automated review section; the left list has no divider or isolated link.
4. **Legacy deep links stay valid**: `?tab=scan|standards|authors` → `workspace`, `?tab=plugins` → `memory`, `?tab=ai` → `model`; FirstRunGuide links move to the new keys.

## Consequences

- The left list drops from 9 + 1 to 7 uniformly named items with no dangling external link; every feature and the Settings → Appearance language switch remain, with no backend change.
- Old bookmarks and IDE deep links land on the merged section through `LEGACY_TABS` rather than silently resetting to the first tab.
