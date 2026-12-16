---
title: Ask, and Search in Knowledge
order: 3
---

# Ask, and Search in Knowledge

The desktop splits these two jobs across two pages, with exactly one entry point each:

- **Home = the console, and it only answers**: one input box, streaming an answer with sources (ADR-0038, decision 2).
- **The Knowledge page = the only search surface**: one search box, hits grouped by project, with scope, source filters and the semantic switch.

Home used to search too — the same input box with an "Ask / Search" toggle, drawing the hit list into the conversation. That was a second copy of the Knowledge search: the two filled in project-name matches differently, so their result sets differed, and the same word answered two different counts on two screens. There is no way to tell which one to trust (ADR-0084). Search now happens only in Knowledge.

> The old `/search?q=…` address and the home deep link `/?q=…` both still work: each **forwards** the query to `/knowledge?q=…`, where the Knowledge page runs it. Old bookmarks, history entries and external deep links never land on a blank page; they just take one extra hop.

## Home: ask

| What it does | Backend |
|--------------|---------|
| Streams an answer plus a `Sources:` list, interruptible | `AskAIWithEvidence` — the same retrieval and prompt assembly the MCP `repotory_ask` tool uses |

With no AI endpoint configured it falls back to the local index and **says so: "keyword matches, not an answer"**. The status chip in the header tells the truth too ("Local only" rather than pretending to be live).

Ask and Knowledge share **one project scope** (the selector at the right of the header) — the only coupling point between the two pages: pick "just this project" on Home and the Knowledge search is scoped the same way.

## Knowledge: search

Hits are **grouped by project**, each group with its own count. A hit opens the note itself; "ask about this" lives in the note detail rather than pushing a hit title back into the home input.

- The query is mirrored into `?q=`, so it can be bookmarked, shared and deep-linked
- The clear button at the right of the search box is ours, not the native one: WebKit's × is pinned to the field's right edge with the text running flush against it, so a long query collided with it at 16px padding and there was no room to put a gap in between
- **Date questions take the temporal channel** (ADR-0070): the date in "what was it solving on Nov 17" / "last Friday's handoff" is parsed into a creation-time window and fused as a third recall arm beside lexical/vector — a Chinese date shares zero trigrams with the ISO date in a title, and embeddings carry no calendar semantics, so those two arms cannot answer date questions in principle. Pure local computation, always on; queries without a date behave exactly as before

## Layout

Home's layout is decided by "is there a conversation", not by an expand animation:

- **Idle**: one large input box, centered on the page, plus the recommendation area.
- **In flight**: the input area **stays docked at the bottom of the page**, and the conversation becomes the page's **only** scrolling region.

This is the desktop's first alignment with the conversation-console model the two IDE panels already use (the stream is the only scroller, the input stays docked at the bottom).

## Home's idle recommendations

- **Quick questions**: four ready-to-send prompts (architecture / handoffs / best practices / todos)
- **Hot projects** (top 6): ranked by recent personal additions — **names only, no numbers**, because project counts, repo counts and added lines have exactly one authority: the dashboard
- **Hot tags** (top 12): every tag in the notes. Home no longer searches on its own; clicking a tag **searches for it in Knowledge** (`/knowledge?q=<tag>`)

## How it relates to the other search entries

| Entry | Scope | Character |
|-------|-------|-----------|
| The search box on the Knowledge page | notes · todos (bounded by the scope selector, all projects by default) | The only search surface: grouped by project, source filters, semantic switch, deep-linkable via `?q=` |
| ⌘K / Ctrl+K command palette | notes · todos · project names | Keyboard-first quick switcher, first action is "new handoff" (see [Command Palette](command-palette.md)) |
| The dashboard's project dropdown | project filter | Filters today's output by project; not a search |
