# ADR-0088: Move language switching into Settings and unify Settings / Review / Code Review into one bottom-of-rail entry

> **Superseded by [ADR-0089](0089-inbox-two-column-and-approval-in-place.md)** (2026-12-29): the bottom-of-rail popover is gone; language switching in Settings (decision 1) stays, Review moved into the Inbox, and Code Review stays in Settings' left list.

- **Status**: Accepted (2026-12-29)
- **Date**: 2026-12-29
- **Related**: ADR-0034 (three-column shell and left rail), ADR-0038 (top-level entry consolidation), ADR-0087 (no content-list mirror in the right rail)

## Background

The left rail used to carry seven top-level entries (four workspace, two review, one system) plus a persistent language-switch dropdown at its foot. Settings, Review and Code Review are low-frequency administration/approval destinations, yet they sat at the same level as the daily Home and Knowledge entries; language switching lived on a globe menu instead of beside theme, palette and density in Appearance settings. The user asked for a cleaner front end: fold language switching into Settings, unify the three secondary destinations into one entry at the current language-switch position, and rebuild that entry using the Settings page's own front-end structure.

## Decision

1. **Language switching moves to Settings → Appearance**: a fourth option group alongside theme, palette and density, reusing the same option-card styling (`settings.languageTitle` / `languageZh` / `languageEn` / `languageApplied`). The rail's globe menu is gone.
2. **One "Manage" entry at the rail's foot**: `SYSTEM_ENTRIES` (`/settings`, `/review`, `/code-review`) move out of `NAV_ENTRIES` into a single bottom-of-rail entrance where the language switch used to be. Opening it shows a two-column popover **using the Settings page's structure**: a vertical `role="tablist"` on the left (Up/Down, Home/End roving focus) and a `role="tabpanel"` on the right with the selected destination's description and an "Open" link. The default selection derives from the current route; tabs can be previewed while the panel is open.
3. **Primary nav shrinks to four entries**: Home, Inbox, Dashboard, Knowledge. Empty group headings are not rendered. `entryForPath` still covers all entries, so top-bar titles and System/Review badges are unchanged; the update dot and code-review alert dot merge into one indicator on the "Manage" button while each tab keeps its own dot.
4. **Boundaries**: routes and page components are unchanged, as are backend / MCP / CoreVersion / schema; existing deep links to /settings, /review and /code-review keep working.

## Consequences

- The primary rail list drops from seven entries to four; language switching and low-frequency administration each have one home. The three destinations cost one extra click, completed in the panel with a description and an "Open" link.
- The collapsed 52px rail likewise shows four primary icons plus the "Manage" button; tooltips and panel placement follow the existing outward-popover strategy.
- Tests updated in `SideRail.test.tsx` (four primary entries + two-column panel) and `AppearanceTab.test.tsx` (language group); i18n, brand and version-drift gates all pass.
