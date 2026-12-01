---
title: AI Integration (MCP/llms.txt)
order: 7
---

# AI Integration

Cinder provides read channels and self-check tools for AI agents, all reusing the same `internal/service` implementation (behavior identical to the desktop app).

## Value proposition: Cinder is a data source for AI, not an AI platform

**Cinder does not host models, does not hold API keys on your behalf, and ships no agent orchestration.** More precisely: it is the **data foundation** — it models raw git information into a structured, indexable, materializable local knowledge base (see [Storage Optimization and AI Value](../storage-optimization.md)); AI tools (Claude Code / Cursor, etc.) **consume** this layer of data through the 26 MCP tools, fetching on demand and searching precisely.

For the argument for why this layer is better than letting AI read git directly, see [Storage Optimization and AI Value](../storage-optimization.md).

A boundary that needs stating: earlier versions of this page claimed "**Cinder does not call any large language model**". **The product has since disproved that sentence** — AI Q&A (v1.15.0) calls an OpenAI-compatible `/chat/completions`, and optional semantic search calls `/v1/embeddings`. The accurate positioning is the sentence above: models and endpoints are **user-supplied**, the capabilities are **off by default**, and keys stay local. The distinction is worth being pedantic about because it decides where privacy responsibility lies — "we don't ship AI" means not one line of your notes leaves this machine unless you explicitly enabled it and typed in your own endpoint; "we ship AI" would not be that promise.

### Configuration keys

The whitelist in `internal/service/config.go` splits into two groups. **Core configuration has nothing to do with models or APIs**:

| Key | Type | Default | Purpose |
|-----|------|---------|---------|
| `auto_import` | 0 / 1 | **`0` (unreleased breaking change: existing databases are normalized to off)** | Whether startup auto-imports knowledge sources (today only `claude` is an automatic source; the other four are manual). **Only the value `1` enables it**: a missing row, an empty string, or junk all mean OFF. The old test was "not equal to `0`", and configuration reads map a missing row to an empty string — so **anyone who never configured it was defaulted in**, a real bug fixed here |
| `daily_code_standard` | integer | `500` | The daily code target (lines per day), used for the dashboard goal display. The name says "code standard" but it is not an AI standard — easy to misread |
| `scan_depth` | integer | `2` | Scan directory depth |
| `git_author` | string | System git user | Affects "My" statistics / heatmap attribution |

**The AI-side keys are all optional, all off by default, and all require you to supply the endpoint** — Cinder brings no service of its own:

| Key | Default | Purpose | What leaves the machine if enabled |
|-----|---------|---------|-----------------------------------|
| `claude_session_capture` | off | Allow reading Claude session transcripts on demand for handoff ([ADR-0010](../adr/0010-session-auto-capture.md)) | Nothing externally, but transcripts are read from disk |
| `agent_instructions_auto` | on | When a project is collected by a scan, write the handoff instruction block into its `AGENTS.md` / `CLAUDE.md` ([ADR-0043](../adr/0043-handoff-instructions-in-agent-instruction-files.md)); `=0` turns the automatic write off | Nothing externally; it writes two Markdown files in the project |
| `openclaw_project` / `hermes_project` | empty | Target project for the two agent-global memory sources; unset means the whole source skips | Nothing |
| `semantic_search` + `embedding_base_url` / `embedding_model` / `embedding_api_key` / `embedding_dim` | off / empty | Vector recall covering FTS5's blind spots ([ADR-0012](../adr/0012-semantic-search.md)) | **Note text** → your embedding endpoint |
| `vector_store` + `vector_store_url` / `vector_store_api_key` / `vector_store_collection` | `local` | Where vectors live: local sqlite-vec, or remote Qdrant / Weaviate ([ADR-0013](../adr/0013-vector-database-selection.md)) | Vectors (not raw text) → your remote store |
| `ai_chat_base_url` / `ai_chat_model` / `ai_chat_api_key` | empty | AI Q&A on the project detail page | Your question + the packaged project context → your chat endpoint |
| `wiki_lint_llm` | off | Gates **only** the contradiction and stale-claim checks in lint; the other three are SQL and need no permission | Page excerpts → your chat endpoint (read-only analysis, writes nothing back) |
| `wiki_compile` | off | Ingest-time compilation: the **only switch that lets a model write into the knowledge base** | Note text → your chat endpoint; returned content is persisted locally, always as pending pages |
| `wiki_merge_suggest` | off | lets the chat model judge whether two pages are one concept ([ADR-0019](../adr/0019-entity-resolution-merge.md)); **requires `wiki_lint_llm` too**, and its only output is a todo — a human performs the merge itself | Both pages' titles + a bounded body excerpt of each (~700 bytes) → your chat endpoint |
| `wiki_community_summary` | off | lets the chat model draft `synthesis` pages (the fifth page kind, [ADR-0020](../adr/0020-community-synthesis.md)); **never scheduled**, and there is no MCP tool for it | Each member page's title + a bounded excerpt (≤900 bytes) → your chat endpoint |
| `community_min_size` | `3` | smallest community worth summarizing; fragments below it are dropped and counted as `dropped_small` | Nothing — a local-only threshold |
| `community_max_size` | `30` | largest community worth summarizing; bigger blobs are reported (as `dropped_large`) and not summarized | Nothing — a local-only threshold |
| `wiki_graph_search` | off | graph-aware evidence ([ADR-0018](../adr/0018-knowledge-graph-foundation.md) lane 2): AskAI's page evidence takes retrieval hits as seeds, expands 1 hop along `ref/part-of/documents` edges and re-ranks with PageRank; when off (the default), `evidencePages` keeps exactly the FTS order it had before | Nothing — a purely local SQL graph walk; if `semantic_search` is also on, page-vector recall inherits that endpoint's consent |

The three key-holding settings (`embedding_api_key`, `vector_store_api_key`, `ai_chat_api_key`) come back masked when configuration is read and are never sent to the UI — the backend holds the real value, the interface shows `********`.

## Semantic search and vector storage (optional)

Lexical search cannot answer "the same fact phrased differently"; vector recall covers that blind spot. The whole chain is off by default and **every failure degrades back to pure lexical results** — turning it on cannot return fewer hits ([ADR-0012](../adr/0012-semantic-search.md)).

- **Guided setup**: `go run ./cmd/vector-init`. It self-checks that sqlite-vec is loaded (create vec0 → write a test vector → KNN round trip → clean up), lets you pick an embedding provider (local Ollama is the default recommendation, or any OpenAI-compatible remote), writes the configuration, and finally points you at the in-app settings to review. Adding `-store qdrant` (or `weaviate`) writes a remote vector store and probes it immediately; **unreachable or unconfigured falls back to local automatically**, so search never gets worse.
- **The first run needs one full rebuild** (one text upload per note). After that, no more rebuilds: note creation, title/body edits and deletions are queued by database triggers and drained in the background every 5 seconds; vectors of deleted notes are removed from the index. When the dimension is unknown or the index does not exist yet, the drainer skips without consuming the queue (guessing a dimension risks dropping the whole index), and when the endpoint is unreachable the queue is kept and retried on the next tick. Details in [Knowledge Base and Notes](knowledge.md).
- **Measure before changing the default**: `go run ./cmd/abeval` runs "lexical vs lexical+vector" against a live database, reporting Recall@k / NDCG@k with a threshold gate. It reads your database but **does not modify it**: the tool runs against a throwaway `VACUUM INTO` copy, so any index rebuild or schema migration the evaluation triggers lands on the copy. Settings → AI exposes the opt-in switch and rebuild action, but until a real labelled query set passes that gate the feature stays off by default — an unproven feature is worse than a default-on one.

### Real-query labelling workflow (Phase 0 gate)

Default-on for semantic search and the ADR-0018 lane 2 graph-aware evidence gate share one **real labelled query set**. Five steps: tools do only the mechanical half, and **the relevance judgement is human-only**:

1. **Fill the corpus first**: labelling quality is bounded by what is in the library. Approve the pending pages on the review tab, then hit **Import Now** for each knowledge source in Settings → Plugins (the six sources are listed in [Knowledge import](../plugins/overview.md); sources whose `openclaw_project` / `hermes_project` is unset skip by design). Run `repotory_integrity` (MCP) to confirm no FTS index drift — **drift silently drops retrieval hits, and must be excluded before labelling**. Acceptance: **at least 10 notes** (target 15; below 10, a single query can dominate the outcome and the gate output is noise).
2. **Export the worksheet**: `go run ./cmd/queryset -seed > notes.tsv`. It reads a throwaway copy and writes nothing to your database; the printed line numbers are the only unit labelling uses.
3. **Label by hand**: each question must be one you would genuinely ask (real questions beat invented ones); fill `relevant=` with the 1–3 line numbers that actually answer it, **no padding**. This is the only fully manual step: the gate measures retrieval against the labels as ground truth, so ground truth guessed from notes by a tool would measure the guesser, not retrieval — **an unreviewed draft must never be used**.
4. **Emit the labelled set**: `go run ./cmd/queryset -emit notes.tsv -out queries.jsonl`. Number-to-id resolution is done by the tool (numbers are bound to their worksheet file — **never mix labelled lines from one worksheet into a freshly `-seed`ed file**, as numbering is re-assigned every run). **`queries.jsonl` is a long-lived asset, kept with the library**, shared by both gates.
5. **Run the gate**: `go run ./cmd/abeval -cases queries.jsonl -k 10 -min-recall 0.05`, printing Recall@k / NDCG@k and `GATE PASS/FAIL`. Also runs on a throwaway copy, never touching your database.

Gate thresholds: M3 default-on needs hybrid−lexical recall@10 gain ≥ 0.05; M7 Lane 2 graph-aware evidence needs a positive evidence+graph vs evidence delta, plus the `page#N` vs `note#N` mixing regression.

### Cross-session memory gate (handoff gate)

There is exactly one hard PMF signal: **can it remember last week's gotcha across sessions?** That had only a qualitative "the handoff lands first" behind it; now there is a repeatable command:

```bash
go run ./cmd/abeval -mode handoff -k 10
```

It needs no labelled set: the probes are derived mechanically from the handoffs already in your library — the first line with content, taken in the order gotcha → decision → change → next step → summary, clipped to one query's length. So "what was recorded at the time" is generated, not written by hand. It reports two things:

- **Reachability (hard gate)**: every recorded handoff must be findable within the top-k of the **production retrieval path** (`svc.SearchAll` — the function behind all five frontend search entry points, the MCP `repotory_notes_search` / `repotory_ask` tools, and the HTTP `/api/search?all=1` endpoint). Not found = `GATE FAIL`.
- **First-position hit rate (`repotory_context`)**: for each project it renders the context an agent actually receives and checks whether the first entry under "## Knowledge Notes" is the newest handoff, printing `context lead rate: N/M project(s)`. This is a **wiring check**, not a quality score.

It also prints `hit@1 / recall@k / ndcg@k` (one row for the lexical arm, one for the hybrid arm). **Those numbers are reported, never gated**: a probe is a verbatim fragment of what was recorded, so a high hit rate is structural — at personal-library scale it measures reachability, not answer quality. Measuring answer quality still needs the hand-labelled query set.

The gate runs against a throwaway copy too, so it never touches your database.

## AI Q&A: how it gathers evidence now

The floating-ball panel on the project detail page has an AI Q&A tab (since v1.15.1 it lives in the panel rather than the page header, sharing the shell and project selector with the logging tab).

Since M6-W2, direct mode **retrieves evidence** instead of pasting the head of the store:

- Two recall paths — **approved knowledge pages** (FTS5; see "Pending and approved" in [Knowledge Base and Notes](knowledge.md)) and **notes** (the existing search path, which includes vector recall once semantic search is enabled) — interleaved by rank position.
- Rendered as a numbered `[P#]` / `[N#]` evidence block under a triple budget of item count, character quota and timeout. The panel lists what it used, how much the budget dropped, and says so explicitly when nothing was retrieved at all.
- Below the answer, **File as page** keeps a good answer in the store: the links it creates come only from refs the answer actually cites (an invented ref resolves to nothing), which is also the query loop ADR-0014 promises.
- When retrieval finds nothing, it **falls back to the previous static pack** (project base plus those ten notes), so the answer never gets less context than before. Note those ten are the **oldest** by `created_at`, not the newest.
- **Handoff records ride their own channel** ([ADR-0040](../adr/0040-unscoped-ask-orientation-and-handoff-evidence.md)): the most recent notes tagged `handoff` enter the evidence set **by time** — the latest one in full, older ones collapsed into a one-line timeline, the same shape `repotory_context` hands to the next session. They enter as **evidence** (numbered `[N#]`, citable, fileable), not as context. They need a channel of their own because keyword search cannot find them: the titles are English (`Session Handoff …`) and the body is a fixed template, so a Chinese question never hits.
- **Session logs are not evidence**: imported `kind=log` notes (auto-imported agent-session transcripts from Codex / Claude and friends) **never** appear under "sources for this answer" — they are the scene of the past, not material for the answer; a single "hello" used to drag environment envelopes into the evidence list, which reads like the assistant inventing noise (measured 2026-11-16). The search surfaces are unaffected: logs stay searchable history, and "what was I doing last week" is still a search.
- **"The whole library" is a scope too**: with the scope set to "all knowledge and all projects", the model also receives a **whole-library catalog** (each project's name, path, repository count and note count). That option previously gave the model **nothing at all** — the whole context assembly was skipped, so it only got the retrieved fragments and did not even know which projects the library holds. The catalog is **deliberately coarse**; tech stack and README excerpt remain project-scoped.

Answers are now **streamed** (since M6-W3 the desktop path uses `StartAskStream` + Wails events, the browser mode uses SSE on `/api/ai/ask-stream`, rendered token by token with cancellation). Limits that still hold, so do not read this as finished: **no tool calls**; pages have no vector index of their own (fusion is notes-only, see ADR-0012/0013), so page recall is lexical and title-weighted; and the evidence quality was measured only on a constructed corpus (Recall@8 / NDCG@8 clearly beat static packing) — **the gain on real libraries is still unmeasured**, which needs a labelled query set. **An answer may now cite the conclusion of a session**: a handoff record is the product of the previous session and **may already be stale** — the model is told "this is data", but it is never told "this is true". **Follow-ups continue the conversation**: the desktop panel and the streaming endpoint send the last 8 exchanges of that conversation with the question (`history`), and the service turns each pair into a real user/assistant message before this turn — without it, "and staging?" reaches the model with nothing to attach itself to, since retrieval only matches literal words and a follow-up's words match nothing.

If nothing must leave the machine, use **Copy AI context**: it puts the packaged prompt on the clipboard and you decide where it goes; no endpoint is called.

A model writing into the knowledge base at all (compilation) requires two further conditions together: `wiki_compile=1` and a configured AI endpoint. Its output is always pending, and unapproved pages never reach retrieval — see [Knowledge Base and Notes](knowledge.md).

## Headless HTTP service and the executable inventory

Beyond MCP there is a second channel onto the same implementation: expose `internal/service` over loopback HTTP for browser mode, scripts and other agents.

```
go build -o cinder-server ./cmd/server
./cinder-server --port 18765        # or env REPOTORY_HTTP_PORT; listens on 127.0.0.1 only
```

- `POST /api/rpc` reflects every desktop binding (JSON body naming method + args) and runs the **same implementation** as Wails; `Startup` / `Shutdown` / `Service` itself are excluded. Write operations obey the same protocol protections as MCP (for example handoff notes refuse to be overwritten by update).
- For browser development use `bash scripts/dev.sh`: it starts the headless API (default 18765) *and* Vite. Running `npx vite` alone yields a page that loads but 502s every request — that is a missing backend, not a broken app.
- **Release assets contain**: the desktop installers (4 platforms), `cinder-mcp-<platform>`, `cinder-capture-<platform>` (the SessionEnd hook's zero-credit capture CLI — the binary behind ADR-0010/0054's primary path), and the VS Code VSIX. `cinder-server`, `cmd/vector-init`, `cmd/abeval` and `cmd/wiki-export` (the read-only wiki export) must still be built yourself (`go build` / `go run`); they are not distributed with releases.

MCP is the only AI execution interface (the `cinder` binary dispatches no CLI subcommands). stdio protocol, the database is opened once per process, 26 tools (including 6 write operations: scan + note create/update + session handoff + daily review + shared conversation writes):

The two ends of the session memory protocol, in sequence:

```mermaid
sequenceDiagram
    participant A as AI Agent
    participant R as cinder-mcp
    participant K as Knowledge base (SQLite)
    A->>R: repotory_context (session start)
    R->>K: resolve project + assemble context<br/>(handoffs first)
    K-->>A: full project context Markdown
    Note over A,K: work: notes_search / ask /<br/>read / create / update
    A->>R: repotory_handoff (session end, summary required)
    R->>K: render to the fixed template,<br/>tag 'handoff', protected from overwrites
    K-->>A: returns note_id
    Note over K,A: the next session (any agent) reads it first via context
```

How to read it: the protocol has exactly **two entry calls** (`repotory_context` to open a session, `repotory_handoff` to close it) and one guarantee in between — a handoff note is written once, tagged `handoff`, and `repotory_notes_update` refuses to overwrite it, so the next session always reads the same record at the top of its context.

### Who executes this write: the cross-process single-writer contract (ADR-0058)

The desktop app, `cinder-mcp` and the session hooks can all open the same `repotory.db` at once. **Only one Cinder process writes the database at a time**: whoever holds `repotory.writer.lock` in the data directory (an OS file lock, released the moment a process dies) is the writer, and every other process forwards its writes to it over loopback HTTP. Three differences are visible to an agent, none of them a tool-signature change:

- **Long writes no longer explode with `database is locked`**: while a backup or a batch compile holds the lock, your write waits in the writer's queue instead of failing after five seconds.
- **"No desktop app required" stays true**: when no other Cinder is running, `cinder-mcp` elects itself as the writer; the desktop reclaims the role as soon as it starts (bounded request — if the agent is mid-write, the desktop keeps forwarding for now).
- **One new error code, `writer_unavailable` (retryable)**: returned when the writer vanished and none could be reached; the message names the remedy (start Cinder Desktop, or simply retry — another live Cinder will take over). It can appear on any write tool; existing codes like `conflict` keep their meaning and are never downgraded by crossing the process hop.

**Did a failed write land anyway?** The contract separates two cases: when the request demonstrably never reached the writer, the client transparently retries once and may take over itself; when the connection broke after the request went out, it is **never auto-replayed** — the ambiguity is reported to you. `repotory_handoff` carries an idempotency key (ADR-0057) and is safe to resend; for `repotory_notes_update`, read the note back with `repotory_notes_read` first.

A **fully offline local model** (ollama / LM Studio) speaks the same MCP; the wiring steps and the recorded real-machine verification are in the [Local Agent Recipe](local-agent-recipe.md).

| Tool | Description | Read/Write |
|------|-------------|------------|
| `repotory_scan` | Cold start: seeds the default scan roots and scans them synchronously, discovering local Git repositories (works with a pure MCP install, no desktop app needed) | Write |
| `repotory_context` | Injects the full project context at session start (tech stack / README / todos / highly relevant notes, with handoff notes pinned to the top). When the approved-page disk mirror exists, the header carries a directory pointer (ADR-0069; `pages_projection=0` turns it off). Optional `path` (an absolute directory / cwd) resolves the owning project — see "Workspace path resolution" | Read |
| `repotory_workspace_resolve` | Resolves an absolute directory to the project it belongs to (and to the scanned repository the directory sits inside), returning a result field-for-field identical to the `ResolveWorkspacePath` binding; when nothing matches it returns a candidate-project catalogue ([ADR-0062](../adr/0062-ide-project-lock-over-mcp.md)). **Agents do not normally need it**: `repotory_context`'s `path` already performs the same resolution server-side; it exists for the human-side client that needs to **display** the resolution (the IDE panels' project lock). Pure read | Read |
| `repotory_config_get` | Reads the full configuration: every settable key's current value plus the scan roots. Secrets are masked to `************` — the response says a key is configured, never what it is. The IDE panels read their provider settings through it ([ADR-0063](../adr/0063-repotory-server-consumer-list.md)) | Read |
| `repotory_config_update` | Updates a single configuration key (the key must be on the service's allow-list; numeric keys reject non-numeric values). **Configuration writes are catalogue-covered since 2026-11-16** (ADR-0063: the owner reclassified them from human-gate to catalogue-covered) and route through the single-writer contract — the IDE panels save provider settings (`ai_chat_base_url` / `ai_chat_model` / `ai_chat_api_key`) through it, with no local service required | Write |
| `repotory_handoff` | Structured handoff at session end (summary/changes/decisions/gotchas/next_steps), persisted to the database and read back pinned-to-top by the next `repotory_context`; notes written this way carry a `handoff` tag, and `repotory_notes_update` refuses to overwrite them. `project_id` is optional and resolved from `path` when omitted. **Note**: a handoff here is a **persisted handoff record**, not the act of moving a live conversation between harnesses or execution environments (that is VS Code's "Hand off a session"; see [ADR-0007](adr/0007-session-memory-protocol.md)) | Write |
| `repotory_notes_list` | All notes | Read |
| `repotory_notes_search` | FTS5 search (query). Optional `path`: notes recorded inside the matched repository rank first — ranking only, nothing filtered | Read |
| `repotory_notes_read` | Read a note by ID | Read |
| `repotory_notes_create` | Create a new knowledge note | Write |
| `repotory_notes_update` | Update note content and metadata (partial update: **omitted fields keep their current value**; refuses to overwrite `handoff` protocol notes). Optional `pinned`: `true` pins the note to the top of its project, `false` unpins it, and omitting it keeps the current state | Write |
| `repotory_notes_organize` | Ask the configured AI to restructure one note into clean Markdown (same facts, better structure; a table-of-contents when the note grew sections, a mermaid flowchart when the content is a process). **Returns a proposal only** (title/tags/content) — nothing is saved; review it, then persist with `repotory_notes_update`. Requires a configured AI endpoint | Read (proposal) |
| `repotory_projects_list` | All projects | Read |
| `repotory_projects_stats` | Project statistics (by id) | Read |
| `repotory_ask` | Q&A: retrieval + a model answer, returned with a `Sources:` list. `project_id` / `path` scope it; the optional **`history`** (`[{question, answer}]`, oldest first, up to 8 turns) is what makes a follow-up work — each pair is sent as a user/assistant message before the new question, and the `[P1]` refs plus `Sources:` block of an earlier answer are stripped (that source list is not resent, so a surviving ref would point at the wrong page). Without an AI endpoint it degrades to keyword matches, labelled as not an answer | Read |
| `repotory_wiki_search` | Search **approved** knowledge pages (concepts/entities/syntheses/sources). With a query, pages rank by relevance (FTS5, CJK-tolerant); with an empty query, the newest pages are listed. `project_id` / `path` scopes to one project. Unapproved pages are never returned | Read |
| `repotory_wiki_read` | Read one approved page in full: body + outgoing links + incoming links + the notes it was compiled from | Read |
| `repotory_agent_score` | Check local AI readiness (DB / notes / search / MCP / llms.txt / SKILL.md / i18n) | Read |
| `repotory_integrity` | Audit data trustworthiness (FTS index drift / orphan rows / cache freshness / coverage) | Read |
| `repotory_ai_audit` | Show what this machine sent to an AI recently: time / endpoint / model / surface (mcp/http/desktop) / characters / whether a local rule blocked it. **Prompts and replies are not included** — the audit trail stores a hash and a size | Read |
| `repotory_ai_review_rules` | Show the local AI review rules and the input/output review switches. Rules are the user's own regexes (one per line, `#` for comments), matched before sending and on arrival; no built-in KEYWORD blocklist. Optional built-in credential/PII presets (`ai_review_presets`, 20 precision-first format rules appended after the user's rules) and entry-side masking before storage (`memory_redact`, replaced with `[redacted:name]`), both default-off (ADR-0068) | Read |
| `repotory_chat` | **Shared conversations** across clients (topics and completed messages sync between Warden and the IDE plugins): `operation` is one of `list` / `create` / `read` / `append` / `rename` / `set_path`. IDs are client-generated UUIDs; replaying the same id with the same payload is **idempotent**, the same id with a different payload errors out and **never overwrites**; `reply_to` may only point at a user message in this thread. Fully **isolated** from knowledge notes, retrieval and approvals — no shared table | Write |
| `repotory_metrics` | Reads the **stored** quantitative overview (repositories / lines of code / today's commits and added-deleted lines / notes / pages awaiting human review). Does not scan disk, run git or refresh caches; an empty `path` means the whole library, and an unknown path returns empty counts rather than global totals; `since` / `until` (`YYYY-MM-DD`, inclusive, max 366 days) add a date-window sum — a window extending past the last scan returns `null` counts with `stale: true`, **not 0** (days nobody scanned are absent from the cache, not proof that nobody worked); `totalLines` is `null` unless the cached language LOC covers the scope completely (it would rather say nothing than invent a total) | Read |

### Readiness vs. data trustworthiness

The two self-check tools answer **different questions** — don't mix them up:

| Tool | Question it answers | Question it cannot answer |
|------|--------------------|---------------------------|
| `repotory_agent_score` | Is this installation configured correctly? (notes present? MCP reachable? i18n complete?) | Whether the data itself is correct |
| `repotory_integrity` | Can the data still be trusted? (has the index drifted? are there orphan rows? is the cache fresh?) | Whether the configuration is complete |

**Why the second one exists**: once the FTS5 index drifts out of sync with `project_notes`, search **silently returns fewer results**, while `agent_score` still reports "Search operational" — it measures connectivity, not content. `repotory_integrity` compares the index's real document count against the FTS5 `_docsize` shadow table (with an external-content table, a plain `SELECT rowid` reads the content table, so it would never reveal the drift) and checks that the sync triggers are all in place. For details, see the [checklist in `internal/integrity`](../../../internal/integrity/integrity.go).

When an AI notices that "the search results seem incomplete", it should run `repotory_integrity` first instead of jumping to the conclusion that the knowledge base has little content.

### Workspace path resolution: which project owns this folder

"Which project is the directory I'm standing in?" was the most common question that used to be unanswerable. The old `ResolveProject` matched with `strings.Contains(project.RootPath, query)` — the stored root had to *contain* the query — so a subdirectory of a multi-repository project (e.g. `/…/CBiPay/pay-common`) never matched, and the `repositories` table, which does record that directory, was never consulted at all. The VS Code extension additionally never sent the workspace path anywhere, and the handoff command refused to run until you had hand-typed a numeric project id.

`Service.ResolveProjectByPath` now does a **four-tier path resolution**, most specific first:

1. a repository stored at exactly the directory → its project (scope = that repository)
2. the deepest repository path that is an *ancestor* of the directory → its project
3. a project whose `root_path` equals the directory → that project
4. the deepest project `root_path` that is an ancestor → that project

The repository tiers (1, 2) beat the project tiers (3, 4) because a repository match names the *module*, not just the container.

**The container restriction (tier 4 only).** Projects with `is_auto_grouped = 1` are scan-time catch-all containers and **may not win by ancestry** — this database genuinely contains one rooted at the user's home directory, so an unrestricted ancestor match would claim every folder under home for it and inject the wrong project's knowledge with no signal, which is strictly worse than "unresolved, pick one". An auto-grouped project may still match **exactly** via tier 3 (deliberately opening that folder is a real answer). Callers can lift the restriction explicitly.

**Matching is reported, not assumed.** Every result carries `MatchedOn`: `repository-exact` / `repository-ancestor` / `project-exact` / `project-ancestor` / `repository-…-orphan` / `unresolved` (a case-folded hit appends `-case-folded`, and a repository tier combined with a project tier reads `repository-X+project-Y`). When nothing resolves, the caller gets the project catalog plus `unresolved` — never a silent guess. A repository whose project row is gone is reported as an orphan rather than as a resolution, because "this folder is a scanned repo whose project was deleted" is a different, actionable diagnosis from "never seen this folder".

**Path semantics.** An ancestor test is segment-aware, never `strings.HasPrefix` (`/a/b` is a string prefix of `/a/bc` but is not its parent directory). Longest/deepest path wins among siblings. Case folding is a **fallback only** — an exact case-sensitive match always wins, because on a case-sensitive filesystem two paths differing only in case are different directories.

**Repository scoping, by rank not by filter.** `note_repositories` existed since the wiki layer's first migration but had **zero writers in the entire codebase**, so any strict "filter notes to this repository" would have returned nothing for every existing project. Two consequences:
- The handoff path now *writes* the attribution: `HandoffInput.WorkspacePath` resolves to a repository and attaches the note to it. Attribution refuses to cross projects (a repository belonging to a different project than the handoff names is not attached), and an attribution failure never fails the handoff — it is reported in `HandoffResult.RepositoryNote` while the note itself is kept.
- Consumers **reorder rather than remove**: in `repotory_context` output, notes recorded inside the matched repository lead and the remaining project notes still appear, preceded by an explicit `_Scope: repository "x" (matched by …)_` line that says so honestly when nothing is attributed yet ("the N project notes below are unfiltered"). `repotory_notes_search` ranks the same way and leaves todos untouched, because the attribution table describes notes.

**Mining no longer answers with an arbitrary sibling.** `GetProjectOverview` keyed its cache by `repos[0].ID` and mined at the project root, so for a container of sibling repositories the tech stack / README / commits shown were whichever repository sorted first. `GetRepositoryOverview(projectID, repositoryID)` narrows mining, cache and commits to that repository (which also gives mining a real git root — the v13 case migration could only invalidate). A repository id that does not belong to the project is **refused**, not substituted.

This resolution lives **server-side** and is shared by the MCP tools and the VS Code extension: `repotory_context` / `repotory_handoff` / `repotory_notes_search` gained an optional `path`, and the extension reads its scope display from the `repotory_workspace_resolve` tool ([ADR-0062](../adr/0062-ide-project-lock-over-mcp.md): the MCP twin of the `ResolveWorkspacePath` binding, calling the same server-side matcher), so the client never reimplements the matcher. Note that in `repotory_context` a `path` that resolves to a project takes precedence over `project_id`/`project_name`, whereas in `repotory_handoff` `project_id` wins and `path` is only the fallback when it is absent. (The tool's own MCP description still calls `project_id` "preferred"; for `repotory_context` the resolving path actually wins — a known mismatch between the description string and `ResolveWorkspace`.)

### Desktop one-click connect (no terminal)

If you installed the desktop app, you never need to open a terminal: under **Settings → Actions → Connect AI clients** (see [Settings](settings.md)) pick a project, tick the clients you want, and press "Connect" once. The desktop app then writes `.mcp.json` / `.cursor/mcp.json` / `.vscode/mcp.json`, optionally installs the Claude Code session hooks (SessionEnd handoff + SessionStart memory brief), **optionally writes the "read at the start / hand off at the end" instructions into the project's `AGENTS.md` and `CLAUDE.md`** ([ADR-0043](../adr/0043-handoff-instructions-in-agent-instruction-files.md)), and kicks off a scan. Open Claude Code afterwards and `repotory_context` already has content to return — no manual rescan.

When the hook is selected, the same form carries a third checkbox: **enable session capture** (`claude_session_capture`, [ADR-0010](../adr/0010-session-auto-capture.md)). It is **one decision with the hook** — a hook installed with the gate off has a dead primary path (read the transcript, write the note, zero credit) and every session end falls back to a model call that costs credit; that is the exact "installed but silent" shape the 2.1 timebox measured. The checkbox defaults **off**: what it widens is what Cinder may read (session transcripts), so the user flips the switch, not the installer. The report states the gate state after the call, and this entry point can only turn the gate **on** — turning it off stays where it was set, under Settings → AI integration.

(Windsurf is the exception: its MCP config is **user-level**, at `~/.codeium/windsurf/mcp_config.json`, and has nothing to do with the project. The other three clients get their config inside the **project directory**, so it travels with the repository.)

The `cinder-mcp` binary that gets registered is looked up in this order: an explicit path → the `REPOTORY_MCP_BIN` environment variable → `PATH` → **the directory the running executable lives in** (in a normal desktop install it sits right next to `cinder`, so one install is enough) → the usual package-manager locations. When it cannot be found, the button says so plainly and points at the install guide instead of writing a config that points at a path that does not exist.

It and the terminal path below are **two implementations of one protocol**:

| Implementation | Shape | Who uses it |
|----------------|-------|--------------|
| `internal/agentinit` | Go, shipped inside the desktop binary | The desktop button + the `cinder-capture init` / `uninstall` subcommands (ADR-0067) |
| `scripts/repotory-init/index.mjs` | node script, zero dependencies | The terminal and the VS Code extension |

The files both implementations produce are pinned to **one fixture** (`internal/agentinit/testdata/contract.json`): `go test ./internal/agentinit` checks the Go side, `node scripts/check-agent-init-contract.mjs` checks the script side (and it checks **both copies of the script** — the source of truth is `scripts/repotory-init/index.mjs`, and the copy bundled in the VSIX is generated by `ide/vscode/scripts/sync-init.mjs`). Change one side and the other goes red immediately: that kind of drift is invisible from either side — both report "registered" while Claude Code received nothing. **The post-uninstall state is pinned too** (ADR-0067): a second fixture, `contract-uninstall.json`, records the residue after a precise uninstall (`null` = the file must not exist), and both checks compare the install output first, then run the uninstall and compare the residue.

A few things the button will **not** do for you (it refuses explicitly instead of guessing):

- **It does not write to the default project or an auto-grouped container**: the default project (`repotory://memory/default`) and the scan-time fallback container are not directories you can connect an AI client to — they do not even appear in the project dropdown.
- **It does not accept an empty selection**: ticking no client is refused, rather than "writing to all four".
- **It does not accept an unknown client name**.
- **A missing directory is reported as missing**, not created on the fly.

The button returns a **machine-readable reason** (`code`) and the interface renders the wording in your language — the backend never returns a hardcoded sentence, which is the rule across the whole repository (see `CheckBackupCopyTarget`).

### One-command registration (repotory-init)

Step one of [ADR-0009](../adr/0009-ide-presence.md): detect the binary and register every supported client with a single command; idempotent and safe to re-run:

```bash
# Recommended: the installed cinder-capture carries the subcommands (ADR-0067), runs in any directory
cinder-capture init --all        # every client + both session hooks + the instruction block
cinder-capture uninstall         # removes exactly that wiring, nothing else

# Equivalent node-script entry point (needs node)
node scripts/repotory-init/index.mjs --with-hook
```

**It runs in any project**: the extension's `Cinder: Register MCP Server` command uses the copy of `repotory-init` bundled inside the VSIX (the source of truth stays at `scripts/repotory-init/index.mjs`, copied in by `compile` and pinned to it by a CI `git diff --exit-code`), so cloning this repository first is not required; nor does it open a terminal — the extension runs the installer silently inside its host process (falling back to `node` only on `ENOENT`/`EACCES`). The node-script entry point above does require you to be inside this repository.

- Detects `cinder-mcp` (override with `--bin`) and registers it with Claude Code (`.mcp.json`), Cursor (`.cursor/mcp.json`), VS Code (`.vscode/mcp.json`) and Windsurf (configs land only where the client's directory exists); JetBrains gets printed manual guidance
- `--with-hook` also installs both session hooks below: the SessionEnd handoff + the SessionStart memory brief (script + merged `settings.json`, backed up before changes; ADR-0066)
- `--with-instructions` also writes the handoff instructions into the project's `AGENTS.md` and `CLAUDE.md` (ADR-0043; an existing block is replaced in place, **nothing outside the markers is touched**, and the file is backed up before changes)
- `--dry-run` previews every write; when the binary is missing it prints install guidance, and `--yes` writes the bare command name `cinder-mcp` (works once installed)
- **Precise uninstall** (ADR-0067): `cinder-capture uninstall` (or `repotory-init --uninstall`) removes only what we wrote — every other server / hook / file byte survives; a user-modified hook script is left in place with a warning; a file that held only the instruction block is deleted; every overwrite is backed up first; a second uninstall is a silent no-op. The subcommands never open the database, and `claude_session_capture` stays default-off (installing the hooks ≠ enabling transcript reading)

### Connect Claude Code manually (alternative)

```bash
claude mcp add repotory -- /path/to/cinder-mcp
```

Or write it into `.mcp.json` (project level) / `~/.claude.json` (user level):

```json
{
  "mcpServers": {
    "repotory": { "command": "/usr/local/bin/cinder-mcp", "args": [] }
  }
}
```

### Automatic handoff at session end (SessionEnd hook)

The real meaning of "zero-cost capture" is not "the agent remembers to call it on its own" — relying on goodwill is the same as making no promise. Claude Code's **SessionEnd hook** turns the handoff into part of the session lifecycle: the moment a session ends, the handoff happens, no matter how good the agent's memory is. This is also the path that lets a new user feel "the next session starts with full context" on day one.

Write it into `.claude/settings.json` (project level, shared with collaborators through the repository):

```json
{
  "hooks": {
    "SessionEnd": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "\"$CLAUDE_PROJECT_DIR\"/.claude/hooks/repotory-handoff.sh"
          }
        ]
      }
    ]
  }
}
```

The companion script `.claude/hooks/repotory-handoff.sh` (remember to `chmod +x`; `repotory-init --with-hook` installs the exact same bytes):

```sh
#!/bin/sh
# SessionEnd hook: make the handoff automatic instead of relying on the
# agent's goodwill. Two tiers (ADR-0054): the zero-credit capture first, a
# bounded headless turn only when that path cannot run.
set -u
cd "${CLAUDE_PROJECT_DIR:-$(pwd)}" || exit 0

# Primary: cinder-capture reads the transcript directly and writes the note
# with no model call at all. --strict makes "wrote nothing" (capture disabled,
# no matching project) exit non-zero, so a failure falls through to the
# fallback instead of reporting a silent success.
if command -v repotory-capture >/dev/null 2>&1 && repotory-capture --strict 2>&1; then
  exit 0
fi

# Fallback: one bounded headless turn, a fraction of the session it preserves.
command -v claude >/dev/null 2>&1 || exit 0
claude -p --mcp-config .mcp.json \
  'This session ended. Call repotory_handoff for the current project: a concise summary plus next_steps. If the project cannot be resolved, call repotory_context once first. Do nothing else.' \
  >/dev/null 2>&1 || true
```

Design points and costs (stated plainly, so the narrative doesn't oversell):

- **Trigger**: fired by Claude Code when a session ends; the trigger reason (`clear` / `logout` / `prompt_input_exit` / `other`) is written to stdin as JSON, and the script can read stdin and skip when appropriate (e.g. "the context was just cleared" doesn't need a handoff).
- **Cost**: the primary path costs **zero credit** — `repotory-capture` (shipped as the `cinder-capture` release asset; the compat name `repotory-capture` lands on PATH at install time) parses the transcript and writes the note with no model call, so it keeps working when credits are gone. Only when that path cannot run does the fallback spend one bounded headless turn. The hook has a default timeout (60s) and the script ends silently with `|| true`, so the session exit is never blocked.
- **Fallback path**: when `repotory-capture` is not on PATH, when `claude_session_capture` is disabled (default off, ADR-0010's privacy gate), or when the cwd matches no project, the non-zero exit from `--strict` makes the hook **fall through** to `claude -p` instead of reporting a silent success; skipped outright when the `claude` CLI is missing; when MCP is not registered, the headless call fails and is swallowed — the protocol requires handoffs to be written through `repotory_handoff`; the hook only guarantees "it always fires" and never bypasses the protocol to write the database directly.
- **Protocol protection**: handoff notes carry the `handoff` tag and `repotory_notes_update` refuses to overwrite them (guarding against accidental clobbering); in the next session, `repotory_context` renders them in full, pinned to the top.
- The hook's event name and configuration fields evolve with Claude Code versions; before wiring it up, defer to `claude --help` and the official hooks documentation.

### The session-start memory brief (SessionStart hook)

SessionEnd guarantees "the memory gets written"; [ADR-0066](../adr/0066-session-start-brief-injection.md) supplies the other half: "the memory shows up at the start on its own". Claude Code's **SessionStart hook** runs `repotory-capture --brief` at the start of every session, and Claude Code injects its stdout into the new session's context — the agent does nothing and already opens with the previous session's exit record.

`--with-hook` installs both hooks at once; a project that only has the SessionEnd hook gains the SessionStart entry by re-running it once, with every existing byte of `settings.json` left alone. The entry it writes:

```json
"SessionStart": [
  { "hooks": [{ "type": "command", "command": "\"$CLAUDE_PROJECT_DIR\"/.claude/hooks/repotory-brief.sh" }] }
]
```

Brief content (`BuildSessionBrief`, 4000-character budget, whole sections dropped from the tail when over):

- The latest handoff (a human handoff leads over auto-captured ones; Gotchas / Next Steps first, over-length cut from the tail)
- A one-line timeline of earlier handoffs (≤3)
- Open todos (≤5)
- **Approved** page titles + one-line excerpts (≤6 pages; pending pages never appear — injection is a read surface under the same human approval gate, ADR-0015)

Design points and costs:

- **Zero model, read-only**: `--brief` opens the database with `mode=ro` (`db.OpenReadOnly`) — no migrations, no table creation, no writer-contract participation (ADR-0058), no pending record. There is deliberately no `claude -p` fallback like SessionEnd's: burning credit or blocking startup is not acceptable at session start.
- **Failure is silence**: a missing database, a cwd that matches no collected project, or a binary off PATH all exit 0 with empty stdout. Injecting an error message into every session of an uncollected folder is noise, not memory.
- **Not a shrunk `repotory_context`**: the brief does no repository mining (git / README); it is a pure database read, cheap enough to run on every session start. Full context remains one `repotory_context` call away.
- **Uninstall**: `cinder-capture uninstall` removes both hook scripts and the matching `settings.json` entries together (ADR-0067); manually, delete `.claude/hooks/repotory-brief.sh` and the matching SessionStart entry.

### Handoff instructions in the project's instruction files (the managed block, ADR-0043)

The SessionEnd hook exists only in Claude Code. **Switch to any other agent and that path is gone** — while this product's whole claim is a persistent memory across agents. So there is a second path that does not care which client you use: write the two instructions into the instruction files the project already has.

`repotory-init --with-instructions` (or that checkbox under Settings → Actions → Connect AI clients) writes **one block into each of `AGENTS.md` and `CLAUDE.md`**, wrapped in markers:

```markdown
<!-- repotory:begin -->
## Cinder memory layer
...call repotory_context at the start...call repotory_handoff before finishing...
<!-- repotory:end -->
```

- **Both files, always — not one chosen per client.** An instruction file nobody reads is **inert**: it produces neither behaviour nor error. Writing both costs one extra file; choosing per client costs a silent break the first time the user switches agent. `AGENTS.md` is the de facto cross-agent standard (Codex / opencode / Cursor / Amp all read it), `CLAUDE.md` is Claude Code's own.
- **The scan writes it — no click.** The moment a project is collected, the block lands (unset `agent_instructions_auto` means on; `=0` disables the automatic write, and the per-project one-click top-up stays). Scan containers, the synthetic default row and projects whose directory is missing are skipped — an instruction file at a container root would apply to every repository beneath it. "Does this need writing" compares the **whole block**, so an older release's block is replaced in place on the next scan while a current block is never rewritten (the repository does not stay dirty). **This is the entire mechanism behind "any agent is registered automatically"**: rather than writing MCP config per client (most of WorkBuddy / Qoder / Trae CN / DSH have no documented config location, and a guessed path is the "the button said it registered, the client sees nothing" failure), Cinder writes the one file every client reads, and the next bullet closes the half that tools would have closed.
- **When the client has no `repotory_*` tools**: the block's last rule has the agent run `cinder-capture --agent auto --cwd .` before finishing — it reads that directory's newest session transcript and writes a handoff with **no model call**. Capture does not care which client ran (the Claude Code / WorkBuddy / Qoder / Trae CN / DSH stores are all readable), so the loop closes without any MCP registration.
- **Who actually reads them** (confirmed by reading two binaries, no longer guessed): Claude Code reads `CLAUDE.md`; Cursor, Codex, opencode and Amp read `AGENTS.md`; **Trae CN reads `AGENTS.md` too** — its `AI.rules.importAgentsMd` setting is on by default while the adjacent `AI.rules.importClaudeMd` is off, so under Trae the `AGENTS.md` copy is the one that takes effect (`.trae/rules` is merely a sibling source); **DSH reads `AGENTS.md` as well** — its chain is `$DSH_HOME/AGENTS.md` → the agents home → every directory from the project root down to the session cwd, and a `CLAUDE.md` that duplicates `AGENTS.md` is rendered once. The two files are therefore not belt-and-braces; they are the union of the entry points each client actually has.
- **Nothing outside the markers is touched.** An existing block is replaced in place (so clicking twice does not stack two blocks), an existing file gets the block appended at the end, a missing file is created. **The content before the block is yours — we own that paragraph, not the file.** A `.repotory-init.bak` backup is taken before any edit and the report lists each file as created / updated / unchanged.
- **It lands in your git.** After the first click, those two files appear in `git status` (or are modified) — that is the shape of the thing called "connect", not a hidden side effect. For a directory where you do not want them committed, install only the hook.
- **The third sentence is the point**: record what the next session would otherwise re-learn the hard way, **not what the commit log already shows**. Without it the instruction just makes agents log activity — the exact shape this product's upstream starved on (0 `idea` notes).

**The honest boundary**: the instruction file turns "write it down at the end" from an event that **must happen** (the hook) into one that **probably happens** — the model reads it, but obeying is not guaranteed. So the two paths **coexist and neither replaces the other**: the hook catches "the user forgot to wrap up", the instruction file catches "the user is not in Claude Code", and both write through the same `repotory_handoff` path, **so a handoff never comes in two shapes**.

Uninstalling can be done by hand — delete what sits between the two marker lines; the block is readable, editable plain text for the user, not hidden state the product has to babysit. `cinder-capture uninstall` (or `repotory-init --uninstall`) also removes the block precisely: a file that held only the block is deleted (back to the pre-install "no file"), and every other byte survives (ADR-0067).

### Connect Cursor / other MCP clients

Add the same `command` pointing at the `cinder-mcp` binary in the client's MCP configuration (Cursor: `Settings → MCP → Add Server`).

## llms.txt and Markdown export (in-app)

- **llms.txt**: `GenerateLLMsTxt` generates a knowledge base overview in Markdown (project directory + tech stack + the 20 most recent knowledge notes), suitable for feeding an LLM to establish context. **llms.txt is an export format** (generated in-app, not shipped with the repository) and is not being expanded into a standalone product direction (see ADR-0006)
- **Note export**: any note can be exported as `.md` with YAML frontmatter (`ExportNoteAsMarkdown`)
- **Claude memory import**: idempotent import from `~/.claude/projects/*/memory/*.md` (see [Knowledge Base](knowledge.md))

## agent-score self-check

agent-score has been merged into the MCP tool `repotory_agent_score`; no separate build is needed. Call it from any MCP client to get the 7-item AI readiness score.

## Why not just let AI read the git repository

A common question: since Claude Code / Cursor can run `git log` and read files directly, why route through Cinder at all? The core answer is **cost and determinism**:

- **Reading is expensive**: every direct `git log` or file-by-file scan is a one-off expense — repeated reads mean repeated tokens;
- **Reading is messy / incomplete**: large repositories inevitably exceed the context window and get truncated, and the model may hallucinate or skip binary files / `.gitignore`;
- **Reading is slow**: recomputing statistics on every call turns a seconds-scale task into a minutes-scale one.

Cinder parses and materializes the raw git data into local SQLite **once at scan time** (`daily_stats` pre-aggregates statistics, `repo_meta` caches mined results, `project_notes_fts` builds the full-text index); after that, AI only fetches on demand and hits precisely through the MCP tools. For the full comparison and storage structure details, see [Storage Optimization and AI Value](../storage-optimization.md).

## Skill card for AI agents

[SKILL.md](https://github.com/sky-jiangcheng/cinder/blob/master/SKILL.md) at the repository root is a capability card written for agents to read (commands, tool table, paths) — feed it to them directly.

### The WorkBuddy skill package

### The skill package (cross-agent)

The root `SKILL.md` is a **platform-agnostic** capability card (Claude Code / Cursor and friends read it on demand); `skill/repotory/` is the **frontmatter-bearing skill package** that each agent discovers in its own skills directory and triggers by description.

**The skill is app-agnostic: one install, and every agent on the machine detects it.** Each agent scans its own user-level skills directory, so installing means dropping the same package into every **detected** agent — one command, no per-app configuration, and no second copy to keep in sync by hand:

```bash
bash scripts/install-skill.sh        # install into every detected agent
bash scripts/install-skill.sh --list # which agents are detected, and their status
bash scripts/install-skill.sh uninstall # remove from every installed agent
```

- **Detection rule**: an agent counts as detected when its skills directory exists on this machine (Claude Code `~/.claude/skills`, Codex `~/.codex/skills`, WorkBuddy `~/.workbuddy/skills`; the list lives in [`scripts/skill-agents.txt`](https://github.com/sky-jiangcheng/cinder/blob/master/scripts/skill-agents.txt) — add one line to support a new agent; the installer and the drift check read the same file).
- **Refresh after an upgrade**: re-run `install-skill.sh` after upgrading Cinder and every installed copy syncs to the repo; the `check-skill-package` gate verifies each installed copy against the repo and goes red with the fix hint when one drifts.
- **Uninstall guard**: `uninstall` only removes copies declaring this repo's `upstream` — your own skill of the same name is never deleted.

WorkBuddy still needs one **Trust** click in the connector management page before the MCP tools appear in the tool list:

```json
// ~/.workbuddy/mcp.json
{
  "mcpServers": {
    "repotory": { "command": "/usr/local/bin/cinder-mcp", "args": [] }
  }
}
```

Package contents:

| File | Purpose |
|------|---------|
| `SKILL.md` | Three-tier fallback access (MCP → HTTP RPC → read-only SQLite), the session memory protocol, routing decisions for all 26 tools, and the list of capabilities agents must not use |
| `references/mcp-tools.md` | Exact parameter signatures per tool, plus the HTTP RPC method mapping |
| `references/data-model.md` | Schema and invariants (topic ownership, migration rules, handoff protection, trigram boundaries) |
| `scripts/repotory-query.py` | Read-only fallback queries when MCP is unavailable (search / list topics / list projects / library stats) |

**Why a fallback channel at all**: when MCP is not trusted, or the environment has no `cinder-mcp`, the agent still needs to reach the knowledge base. The read-only fallback goes straight at `project_notes_fts` through `sqlite3` and only issues `SELECT` — but it cannot compensate for FTS index drift, which is why MCP comes first.

**The agent-side boundary is unchanged**: the package spells out which bindings are desktop-only (create / rename / delete a topic, file a note under a topic, merge projects, compile and approve wiki pages) — those are **organizing and review acts, and they belong to a human**. The skill package does not let agents cross that line.
