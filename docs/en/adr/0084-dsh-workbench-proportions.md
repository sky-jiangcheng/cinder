# ADR-0084: Second-pass calibration of the desktop workbench to DSH proportions — module ratios, button family, duplicate entry points

- **Status**: Accepted (2026-12-16)
- **Date**: 2026-12-16
- **Related**: ADR-0082 (five-zone shell and three-axis theming; not overturned here), ADR-0034 / 0042 (shell and page shell), ADR-0050 (warm-ink family; untouched), ADR-0038 (desktop information architecture)

## Background

ADR-0082 replaced the shell with a neutral, high-density workbench, but only the **skeleton**: five zones held, the three token axes were separated, colour was unified — while the **proportions and control family inside the pages** stayed as they were before the migration. Reviewing the shipped screens exposed three structural problems that no palette change fixes:

1. **No subject in the proportions.** The dashboard's goal card and its five summary numbers ran `1 : 1.4`, so neither read as the page's subject; the home composer was 820px against a 900px recommendation grid, which reads as "misaligned", not "deliberately inset"; the settings panel was a 1120px white board with the label at the far left.
2. **Every page invented its own button row.** The dashboard toolbar carried six peers (date, search, all/starred, sort, update agent files, rescan), the review page four, the knowledge page four stacked filter rows. Outlined buttons, grey buttons, pill chips and a dashed-box toolbar were mixed with no shared primary / secondary / ghost / danger ranking.
3. **The same thing said twice.** The top bar printed "Workspace / Dashboard" while the page's h1 said "Dashboard"; the rail's footer had a theme switch and settings → appearance had another; the review empty state repeated the lead sentence directly above it.

The user asked for the UI to follow the DSH workbench: module ratios and button styles optimised the same way, with no duplicated functions or buttons on the desktop. Two things were confirmed in review: **theming stays dual (both light and dark get the treatment, the graphite blue stays — DSH's dark brand is not adopted)**, and the scope is **the shell plus every main page**.

## Decision

### 1. What we borrow is DSH's proportions and control language, not its colours

DSH specs measured at 1280×800:

| Item | DSH | Cinder |
|---|---|---|
| Rail | 248px / padding 12 / row 36 / radius 10 / group label 12px uppercase | 240px (folds to 56) / 12 / 34 / 8 / 12px with wider tracking |
| Top bar | 48px, title 15px/600 + badge, 28px icon buttons | 48px, same title size + group badge, 260px search + inspector toggle |
| Tab strip | 40px, 13px, 2px underline, no fill | Same (`.tab-btn` at 40px, `--text-subhead`) |
| Content column | 676px fixed, centred, generous whitespace | Three measures: data 1180 / reading 820 / form 880 (`--content-max` / `--reading-max` / `--form-max`) |
| Composer | radius 16, hairline edge, no shadow, round 32px send | radius 16, `--border-subtle`, no shadow, round 30px send |
| Buttons | primary: filled, no border, 36px, radius 10; secondary: surface fill, no border; icon 28 | primary `--control-h` 30, radius 8, filled; secondary = default `.btn` surface; new ghost; icon 30, radius 6 |
| Cards | no border, layered by surface, radius 10–12 | radius 12, `--border-subtle` hairline only, resting shadows removed |

**Colours are not borrowed.** DSH is near-black plus bright blue; Cinder's `graphite` and `warm` palettes are untouched. The reason: ADR-0082 had just made the palette a swappable axis, so changing the default colour to "look like DSH" would overturn the brand reasoning of the previous decision — while proportions and control language are portable on their own.

### 2. Four button ranks; the outlined default is deleted

`.btn` moves from "outlined default button" to a **surface button** (`--bg-tertiary`, transparent border kept in the box model so a focus ring never shifts the row); `.btn-ghost` is added (no fill until hover); `.btn-primary` (filled with `--accent-fill`) and `.btn-danger` (transparent red text, soft red on hover) stay.

Call sites changed in one pass: dashboard "update agent files" → ghost, "rescan" → primary (the page's only primary verb); review "reload / run lint / community synthesis" → ghost with "compile" still primary; code review "refresh" → ghost; knowledge tag chips from 14px pills to 24px-high radius-6 chips whose active state is `--accent-soft`, never an outline.

**Why delete the outline and not the fill:** six outlined buttons on one screen all weigh the same, so nothing tells the reader what to press first; fill expresses rank, an outline only says "this is a control". DSH's toolbars carry no outlined buttons — hierarchy lives entirely in fill and ghost — and that part is copied verbatim.

**One segmented shape, not two.** The dashboard's "all / starred" used `.filter-toggle` + `.filter-btn`, while "yesterday / today" (DatePicker) and the project page's "week / month / all" (ScopeToggle) used `.seg-chip` — a bare transparent button whose only sign of life was a hover fill; on a light theme that is a row of words that happen to be clickable. Both moved onto `.filter-toggle` and the four `.seg-chip` rules were deleted. The selected segment changed from `--bg-secondary` + `--shadow-sm` to `--bg-selected` with an inset hairline: a resting control should not carry a drop shadow, and on the dark theme `--bg-secondary` is *darker* than the trough, so the "raised" segment actually read as a dent.

**Settings stops printing the section name twice.** The left nav says "Appearance / Daily review / Code standard", the line above the panel says what the section is for, and the card then printed a 17px `<h2>` with the same words — the third copy. The six section `<h2>`s are gone (Author config and Appearance also lost the `.section-desc` that restated the panel summary word for word), leaving only headings that are real subsections ("Palette / Mode / Density", the plugins page's five groups). A card is now "nav name + one summary line + content", which gives each section about 40px back above the fold. Dropping the visible heading does not drop the outline: the panel carries a `visually-hidden` `<h2>` with the section name and every card-level title is an `<h3>` (`.settings-group-title`, plus the new `.settings-block-title`; both 15px/600), so h1 Settings → h2 section → h3 block holds and heading navigation still announces which section you are in.

### 3. One page, one title, one action slot

- **The top bar prints the page name once.** The "Workspace / Dashboard" breadcrumb is gone — the group is already lit in the rail and the page name is the page. `navEntries.titleKey` is added: the bar prefers it, so home reads "Knowledge Console" and inbox reads "Action inbox", and the duplicate in-page headings (home consoleTitle, inbox 28px h1) are removed while the `visually-hidden` h1 stays for screen readers.
- **Page verbs live in the page's own toolbar.** The bar keeps only the two genuinely global controls (⌘K search, inspector toggle) — and the toggle is drawn only while the inspector is open (see 5).
- **The rail's theme switch is removed.** Settings → Appearance is that feature's real home; the rail's three-way switch was a second entry for the same thing and cost a footer row. The language switch stays — **it is the only entry** (settings has no language item), so removing it would remove the feature.

### 4. Per-page consolidation of duplicates and ratios

| Page | Change |
|---|---|
| Home | in-page 28px title removed (the bar prints it); composer and recommendation grid share 900px; three cards top-aligned rather than equal-height (they hold 4/3/12 items; stretching only moved the emptiness inside); send button round |
| Dashboard | hero 1 : 1.4 → 1 : 1.5; goal card loses its gradient and shadow; the toolbar becomes a band ruled above and below instead of six flat peers, "update agent files" demoted to ghost and "rescan" promoted to primary |
| Knowledge | the four filter rows (kind / pinned / tag cloud / topics) go into one `--bg-tertiary` rounded band that reads as one question — *what am I looking at*; the segmented switch inside it switches to `--bg-secondary` so selection is visible; the AI delegation strip loses its dashed outline (a 1px dashed box reads "drop files here" while it actually means "generate a summary"); "132 notes" and "quick create / import Claude memory" collapse from two rows into one — the count is the sentence, the buttons are its verbs — so the notes body draws its own count and stops reporting it upward |
| Review | four peers become one primary plus three ghosts; the pending empty state drops the sentence that repeated the lead above it; the 920px reading column stays |
| Inbox | 28px heading removed; five separate rounded cards become one sheet with hairline dividers; sub-items indent as rows, not as nested cards; the whole body is capped at form measure |
| Settings | "nine tabs in one row" becomes a **196px section nav plus a panel** (panel capped at `--form-max`; `align-items: flex-start` is what gives the sticky nav something to slide within). Nav entries reuse the rail's shape — 34px row, radius 8, filled when active, 600 weight — and the strip stays a real tablist with Down/Up and Home/End; below 900px it folds back into a scrolling row whose two 12px end fades say the row continues (the fade lands on the padding, never on a label). `.settings-section` loses its shadow and hands the width cap up to the panel column |
| Code review | "refresh" demoted to ghost; the rest unchanged |

### 5. One state, one icon

A user screenshot circled two identical panel icons on the right of the top bar and said "it's duplicated". It was not a render bug — two real controls had collided on one line:

- the bar's `iconBtn` (`panel-right`, `aria-pressed` for the inspector), centre y≈24 inside the bar;
- the folded inspector's right-edge `.handle` (28px wide, `padding-top: 18px` plus a 16px glyph), centre y≈26.

Vertically they were on the same row, horizontally 44px apart, so the same button appeared to be printed twice.

**Fix: while the inspector is folded the bar draws no toggle, only an empty 30px slot.** The folded `.handle` is already the way back and carries more information (the unread badge); a second "expand" button in the bar would be a second entry for one state. The slot stays because the ⌘K chip is pinned right by `margin-left: auto` — drop the slot and the chip jumps 30px every time the inspector folds or unfolds.

Two alternatives were rejected: **swapping the handle's glyph for `panel-left` or a chevron** (two icons still share the line; the reader just has to compare their shapes to learn which owns what), and **stripping the handle's glyph so only a thin strip remains** (a bare 28px strip has no affordance; nobody clicks a solid vertical line).

The test was rewritten accordingly: it used to assert that the folded bar offers an "expand context rail" button with `aria-pressed=false`; it now asserts that **that role does not exist while folded**, while the open state still has the single switch with `aria-pressed=true`.

## Consequences

- **Positive**: primary / secondary / ghost rank consistently on every page; three content measures give reading pages and data pages the width each needs; the bar and the page no longer print the title twice, so the first screen moves up 40–70px nearly everywhere; the rail loses an entry that duplicated settings; the knowledge first screen goes from four control rows to one band plus one count-and-verbs line; settings turns from a menu bar into a second-level rail inside the shell's own rail, so "where am I" has the same shape at both levels.
- **Cost**: `.btn`'s default look turns from outline to fill, so any page layering its own border on `.btn` needs regression (every page was screenshotted in both modes this round); `--radius-*` moves +2 while warm keeps 8/12/18/24, so the two palettes' radius scales now differ more; `navEntries` gains an optional `titleKey`, and `TopBar` / `SideRail` props each change once (`SideRail` no longer takes `themeMode` / `onThemeChange`); settings' tabs move out of `<PageShell header>` into the body, so on a long form the nav follows by `sticky` rather than by "pinned header", and `.settings-section` no longer caps its own width — anything else reusing that class must constrain its column.
- **Unchanged**: database schema, `CoreVersion`, MCP tool face, brand master, the three-axis theming mechanism, and the `--row-h` / `--control-h` density switch semantics; all four CSS gates (`brandTokens`, `semanticInk`, `selectArrow`, `proseSurface`) keep their contracts.
- **Verified**: `tsc --noEmit`, `eslint src`, full vitest (76 files / 595 tests), `check-i18n-keys`, `check-docs-mirror`, `vite build`; every page screenshotted at 1440×900 in both light and dark (home, dashboard, knowledge, review, code review, settings, inbox), plus the inspector's folded and open states captured separately to confirm the bar always shows exactly one panel icon.
