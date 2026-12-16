# ADR-0085: Home only answers; search belongs to Knowledge

- **Status**: Accepted (2026-12-16)
- **Date**: 2026-12-16
- **Related**: ADR-0038 (desktop information architecture: home is the console, `/search` folded into it), ADR-0077 (progressive search job), ADR-0084 (workbench proportions and duplicate entries — this is the continuation of its "say one thing once")

## Background

ADR-0038 decision 3 folded the standalone `/search` page into the home console: one input box, an "Ask / Search" segmented control in the header, and switching to search drew the hit list into the conversation, grouped by project.

What shipped was two retrievals on two pages: home ran `searchAll` plus a client-side project-name match, while the Knowledge page ran `runProgressiveSearch` (lexical / vector / temporal arms, scope selector, source filter). **The same query produced different result sets** — home added project-name hits, and Knowledge picked notes or approved pages depending on `?view=`. The user saw "search 网关: 7 hits on home, 5 in Knowledge" with nothing to say which one to believe. Those were not two entries; they were two answers.

The Knowledge search box also had a visible defect: a long query ran to the right edge and was covered by WebKit's native clear button ×, the last characters and the × printed on top of each other.

The user's request landed on two points: **search should happen in the knowledge base, and home should just be Q&A**; fix the occlusion on the search box along the way.

## Decision

### 1. Home loses its search mode; retrieval happens only in Knowledge

What was removed (deleted, not hidden):

- the `ConsoleMode` type and the `mode` / `searching` / `searchSeqRef` / `searchCancelRef` state;
- `runSearch`, `groupHitsByProject`, the `SearchResults` subcomponent, `handleAskAbout` ("ask about this"), `switchMode`;
- the "Ask / Search" segmented control, the effect that ran a `?q=` search on this page, and the `projectsReady` latch that existed only to "wait for projects, then search";
- the whole `.modeSwitch / .modeBtn / .avatarSearch / .searchResults / .hit* / .searchRefining` CSS family (~205 lines).

One path is left on home: input → `AskAIWithEvidence` → streaming answer with source cards.

### 2. Old links forward people to Knowledge instead of silently dropping them

`/?q=x` and the older `/search?q=x` are still in bookmarks, history and external deep links. Home reads `?q=` and does `navigate('/knowledge?q=' + encodeURIComponent(q), { replace: true })`: **the word travels in the URL and nothing is retrieved on the way**. `replace` keeps a pointless home → home entry out of the history, so the back button still returns where the user came from.

Home's hot tags do the same, jumping to `/knowledge?q=<tag>`. A tag means "search for this word", not "search for this word here".

### 3. Search messages from old history are dropped on load

`loadDialogue()` gains `m.kind !== 'search'`. Earlier builds saved hit lists into `localStorage`, and the rendering branch is gone — kept, those records would render as a series of answers with no body. The `DialogueMessage.kind` field stays, only so history loading can recognise them.

### 4. The clear button is ours, replacing WebKit's native ×

WebKit's `::-webkit-search-cancel-button` is pinned to the field's right edge and **the text runs flush against it**: at 16px right padding a long query overlapped it outright, and raising the padding to 34 / 40 / 48px only turned the overlap into a collision (the engine clips text at the padding while placing the button just inside that padding, leaving no room to put a gap there) — anything larger just wastes half a line on that button.

So: `::-webkit-search-cancel-button { appearance: none }` turns the native one off, and `.search` carries a 20px custom button (`right: 9px`, shown only when `query` is non-empty) with 38px of right padding reserved for it and a little air. That also fixes a second thing: the native × is a different glyph on Windows and Linux, while ours is the same on all three.

**The packaged app then exposed a second layer: the field also wore the global `form-input` class.** That sheet's `padding: 0 var(--space-3)` has the same specificity as this module's rule, so which one wins is a matter of sheet order — in dev the route sheet lands last (module wins), but in the packaged app the global sheet settles after it (global wins), collapsing the reserved gutter from 38px to 12px: a long query reached the border and the custom × was buried under the text. The same CSS reproduced fine in local Safari; it only surfaced inside the `wails build` WKWebView, which is why the first cut of the custom button looked like it had fixed nothing. The lesson is not to bet on cascade order: this is the page's primary input, not one cell in a form, so it stops borrowing `form-input` and declares its whole box — border, radius, fill, `height: var(--control-h)` to line up with the toolbar's other controls, hover and focus states — plus a test that pins the constraint.

## Consequences

- **One page, one job.** Home is the Q&A console, Knowledge is the search surface, `⌘K` is the keyboard switcher. Their scopes differ, and none of them has to explain any more why the numbers differ.
- **`?q=` drops from "a second entry" to "a forward".** Home no longer needs `projectsReady`, nor the client-side project-name match it did for deep links — that patch is deleted with the search mode.
- **Five search-mode tests became four "search only in Knowledge" tests**: no segmented control, `?q=` forwards to `/knowledge`, hot tags forward, search messages in old history are dropped; plus one Knowledge test that the clear button appears only with a query and empties it.
- **The Knowledge search box now carries the only search entry**, so the stale "the Knowledge search box is a view filter" wording in `docs/features/search.md` and `docs/features/knowledge.md` is corrected — it was cross-project retrieval all along, bounded by the scope selector.
- With no second entry, adding to retrieval later (a new recall arm, exporting hits, batch actions) is one place to change and one place that can go inconsistent.
