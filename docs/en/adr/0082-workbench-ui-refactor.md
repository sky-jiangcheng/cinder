# ADR-0082: The desktop shell and design system move to a neutral, high-density workbench

- **Status**: Accepted (2026-12-15)
- **Date**: 2026-12-15
- **Related**: ADR-0034 (three-column shell), ADR-0038 (desktop information architecture), ADR-0042 (page shell), ADR-0050 (family design standard), ADR-0080 / 0081 (plugin and wrap-up work untouched in this batch)

## Background

The desktop shell still has ADR-0034's three columns: a 72px icon rail, the content area, and a 288px context rail. Above it sits only a drag strip; the status bar lives solely in the dashboard's page footer. The visual language comes from ADR-0050's warm-ink editorial family: serif headings, 8/12/18/24 radii, hierarchy expressed through colour. Roughly 12.3k lines of CSS have accumulated across components and pages, with font sizes, row heights and control heights scattered as literals.

The problem is not one ugly control but the **structure**: primary navigation has icons but no grouping, breadcrumbs and global search have no fixed home, the right rail occupies 288px whether needed or not, and density cannot be changed globally. The user asked for a UI that "keeps up with mainstream workbenches", then ruled on the reviewed prototype item by item: a neutral graphite-blue accent, the brand mark unchanged, compact density moved into settings, and the ADR-0050 warm-ink system kept as a theme rather than discarded.

The confirmed scope is **the desktop shell plus the design system**. The JetBrains plugin and VS Code webview are outside this batch; they keep their existing form and are not forced to migrate alongside the desktop.

## Decision

### 1. Three orthogonal axes, three attributes

| Attribute | Values | Governs |
|---|---|---|
| `data-palette` | `graphite` (default) / `warm` | colour, display face, radii |
| `data-theme` | `light` / `dark` | light/dark mode |
| `data-density` | `comfortable` / `compact` | row and control heights |

The name `data-theme` and its meaning (mode) stay: 17 selectors, `useTheme()` and two CSS gate tests already read it, so renaming is pure churn. A single four-value attribute (`light|dark|warm|warm-dark`) was rejected — every new palette would double the enum; with three axes a third palette adds one block.

**Token names are frozen; values may move.** 12.3k lines of CSS consume the existing names; renaming would turn "change a colour" into a whole-app rewrite. ADR-0050's warm-ink values are carried over byte-for-byte under `data-palette="warm"`, demoted from *the* palette to *a* palette; users who liked the old look lose nothing.

- Graphite: line `--accent` `#4C5F73` light / `#93A8C0` dark; fill `--accent-fill` `#4C5F73` light / `#55697F` dark.
- Warm: `#34322D` ink + `#F7F4EE` paper + `#A2441A` Ember + IBM Plex Serif headings + 8/12/18/24 radii, all retained.
- The brand mark does not follow the theme: it still derives from the `build/icon.svg` master, and `--brand-ink` / `--brand-paper` are declared once in `:root` only; no palette or mode may redeclare them.

**A line accent and a fill accent must be separate tokens.** In dark mode a line has to be light enough to read, while a filled button must stay deep enough to carry white text; one value cannot serve both — this is how dark-mode buttons historically became unreadable. Likewise `--border-default` draws control boundaries (WCAG 1.4.11 ≥3:1) while `--border-subtle` is a decorative divider; keeping them distinct allows a quiet UI without losing control legibility.

### 2. Five-zone shell

| Zone | Size | Contents |
|---|---|---|
| Left rail | 216px (folds to 52px) | Grouped text navigation (Workspace / Review / System), theme switch, language switch |
| Top bar | 40px | Breadcrumb + ⌘K search entry + inspector toggle; also the drag strip on macOS |
| Main | Fluid | Routed pages; ADR-0042's pinned header + independently scrolling body remain |
| Inspector | 300px (folds to 30px) | The context rail's two blocks; its collapse handle moves to the top bar |
| Status bar | 24px | Lifted from the dashboard footer to app level, shared by every page |

The icon-only rail survives as the folded state, no longer the default. `SideRail` and `ContextRail` collapse state still lives in localStorage (`repotory:rail-collapsed` / `repotory:context-rail-collapsed`). A new `TopBar` hosts the breadcrumb and concentrates the inspector toggle, so two collapse handles no longer each consume a rail header.

### 3. Density is a setting, not a compile-time constant

`--row-h`, `--control-h` and `--control-h-sm` are the only density sources. Shared buttons, inputs, segmented controls and table rows all derive their heights from them: 32/28/24 comfortable, 26/24/20 compact. The prose surface (`--text-prose` / `--leading-prose`, 16px / 1.7) **does not shrink with density** — compact compresses chrome, not what the user is reading.

New table and segmented-control primitives (`.data-table*`, `.filter-toggle` / `.filter-btn`) are wired into the audit table so pages stop inventing their own row heights. Resting panels are separated by hairlines; shadows are reserved for layers that actually float (menus, dialogs, toasts).

### 4. Preference storage and canvas repaint

`repotory-theme` keeps its key and its `gitboard-theme` migration logic; `repotory-palette` and `repotory-density` are added. `useAppearanceKey()` subscribes to all three attributes — `TrendChart` and `GoalRing` paint with canvas using resolved token values, so subscribing only to `data-theme` meant switching palettes did not repaint them.

### 5. Gate tests

`brandTokens.test.ts` expands from light/dark to all four palette×mode blocks: it asserts WCAG **properties** (AA 4.5:1, 1.4.11's 3:1) rather than magic numbers, and checks that all 20 `--preview-*` catalogue values equal the live token they depict. Three CSS text gates (`semanticInk`, `selectArrow`, `proseSurface`) keep their contracts: doubled selectors, inline SVG plus `no-repeat` for selects, and the serif reading ramp must not be silently lost in the migration.

## Consequences

- **Positive**: a colour change is a token edit, with no need to migrate 12.3k lines line by line; one switch compresses every page; the five-zone shell gives breadcrumbs and global search a fixed home; the warm palette loses nothing.
- **Cost**: three new localStorage keys and one hook; `StatusBar` moves from the dashboard to app level; shared fixed heights become token-driven, so pages relying on the old local 34px/28px overrides need regression checks.
- **Unchanged**: database schema, `CoreVersion`, MCP tool face, brand master, and the name and semantics of `data-theme` as the mode attribute; JetBrains / VS Code plugin UI is not migrated in this batch.
- **Verified**: `tsc --noEmit`, `eslint src`, full vitest (75 files / 584 tests), `vite build` and `check-brand` all green.
