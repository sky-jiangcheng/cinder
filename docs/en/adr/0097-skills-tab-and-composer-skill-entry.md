# ADR-0097: Skills as a standalone settings tab and a composer skill entry

- Status: Accepted (2026-12-29)
- Related: ADR-0090 / 0092 / 0093 / 0094 / 0095 / 0096, `docs/product/2026-12-29-skill-import-roadmap.md`

## Context

Two cases of "installed but unusable":

1. **Skill management was buried inside another tab.** ADR-0096 turned the skill area into a full management console (list maintenance, bulk actions, cleanup policy, approval cards), but it still lived as a "Skill packages" group inside the "Memory & integrations" tab. That tab is about knowledge sources, global-memory targets and session capture — a different job. Users had to scroll a source list to maintain skill packages, and the nav item never said the tab held them.
2. **The conversation console had no usable skill entry.** ADR-0092's "Select skill" was a row of 11px muted chips printed in the composer footer next to the "Enter to send" hint. It read as static text rather than a control, so an enabled package looked like there was no way to attach it to a question.

## Decision

1. **Skill management becomes its own settings tab**
   - New `skills` tab key, inserted between "Memory & integrations" and "Model & search"; `skills.tabs.skills` / `skills.tabDesc.skills` added in both locales.
   - `SkillsSection` is renamed `SkillsTab`; its root changes from `.settings-group` to a top-level `.settings-section` card (the old "Skill packages" group heading is dropped — the tab nav item already carries that name, and one fact appears once). The "Memory & integrations" tab no longer renders the skill area.
   - Backend bindings, the MCP tool surface, `CoreVersion` and the schema are unchanged; this is a front-end information-architecture change only.

2. **The skill entry point moves inside the input box**
   - New `SkillPicker` component: the trigger sits inside the input box, left of the send button, labelled "Select skill" or with the selected package name. Clicking opens a fixed-position panel listing the enabled packages (name, description, a "scripts blocked" badge); clicking one selects it, clicking it again clears it. The panel footer links to "Settings → Skill packages".
   - The panel is `position: fixed` and measured from the trigger's rect: the idle console body scrolls and the active one is `overflow: hidden`, so an absolutely positioned panel would be clipped by the input row.
   - The old footer chip row and its styles are deleted — skill selection now appears in exactly one place.
   - The selected package travels with the question (`skill_name` → `StartAskStream` / `/api/ai/ask-stream` / MCP ask chain unchanged); nothing is sent when no package is selected.
   - With no enabled package the button does not render at all, so the composer stays clean.

3. **UTF-8 pinned for restricted script execution**
   - `SkillRunScript`'s child environment gains `PYTHONIOENCODING=utf-8` and `PYTHONUTF8=1`. The Windows console code page is cp1252, so a script printing Chinese with `ensure_ascii=False` died with `UnicodeEncodeError` before it produced its JSON contract (this is what turned the `windows-latest` CI job red).
   - The remaining environment (`PATH` / `LANG` / `LC_ALL`) and the "inherit no AI keys or proxy credentials" boundary are unchanged.

## Consequences

- Skill packages have their own place in the settings nav; maintenance no longer depends on a scroll position inside the memory tab.
- On the console, which packages are installed and which one is in play are visible and changeable on the input box, before the question is asked.
- Settings goes from seven sections to eight (ADR-0090's seven-section structure is extended by a new capability domain); naming stays a four-character noun phrase.
- Skill scripts that print Chinese no longer fail on Windows for code-page reasons; POSIX behaviour is unchanged.
