# ADR-0086: Code intent goes through server-side pre-fetch; stop making the model wander in note search

- **Status**: Accepted (2026-12-22)
- **Date**: 2026-12-22
- **Related**: ADR-0079 (chat reads source + grounding gate — this is the continuation of its half where "the tools were built but the model doesn't use them"), ADR-0074 (stats questions routed by structural signals), `cinder-stats-prefetch-design` (the same pattern: the server does the work for the model and injects authoritative data)

## Background

ADR-0079 gave the chat console three source-reading tools — `grep_code` / `read_source_file` / `list_repo_files` — **registered service-internal only, never in the MCP surface**. The tools existed, but one real question exposed the other half of the problem.

2026-12-22: the user asked, in the CBiUnion project, "where is the logic in FaceIdController that gets the face-verification token". That code had been pushed at 13:58 the same day (`709c4fe`, fix-union branch) and was on disk. The AI answered "I can't find it, likely because the tool is looking at another branch's working copy", along with a 429 quota error. Investigation showed checkout branch, merge state, and on-disk files were **all fine** — `grep_code` returned the real path and line numbers for the same question on the spot. The AI's "another branch's working copy" was not a tool result; it was a guess after note search came up empty and the round budget ran out.

This is the same failure recorded in ADR-0079's background and already nailed down by `cinder-stats-prefetch-design`: **the configured model (especially free reasoning models) is not obliged to call tools**. Stats questions already had a server-side pre-fetch safety net; code questions did not — the tools were built, but whether they were used was up to the model, so "ask about code" spun on `search_notes`, burned its rounds, and produced a "can't find it" fabrication.

An evaluation of "should code retrieval move to a more modern engine" ran in parallel: LSP needs a language server per language (jdtls is especially heavy for large Java repos and hard to ship in a desktop app), tree-sitter pulls in CGO, and vector indexes conflict with the zero-egress stance and age poorly (the local codegraph index had frozen for nearly two months because `sourceDir` broke). The conclusion was **layered enhancement, no engine swap**: real-time `grep_code` stays ground truth, code intent is pre-fetched and injected server-side, the symbol layer reuses the existing codegraph, and no LSP/tree-sitter/vector is added. This ADR lands the "pre-fetch injection" layer.

## Decision

### 1. Code intent is pre-fetched server-side, mirroring the stats pre-fetch

Add `internal/service/ai_code_prefetch.go`, isomorphic to `ai_stats_prefetch.go`:

- `looksLikeCodeQuestion()`: fires only on a **code-intent signal** (这段/实现/定义/调用/哪里… in both languages) AND a **symbol-shaped token**; meta-questions ("how should I phrase this") and stats questions don't trigger. Stricter than stats because a whole-repo grep costs more than a git stat.
- `extractCodeTokens()`: extracts in order backticks → filename → qualified name → camelCase → snake_case; does **substring dedup** (`FaceIdController.java` no longer also yields `FaceIdController` and wastes a slot — a fix the tests exposed), at most 3 tokens.
- `prefetchCodeBlock()`: pre-fetches only when `projectID > 0` (without a scope there are hundreds of repos and a whole-repo grep can't cope); reuses `repoRoots` (same resolution as stats and code tools) to grep each repo live, rendered as a `Live source hits` authoritative block, **each hit prefixed with its repo name** (e.g. `pay-portal/src/main/java/...:40`) so the model knows which sub-repo a hit landed in.

### 2. No index — freshness first

Pre-fetch hits come from live working-tree traversal, **no index lookup**. Reason: indexes go stale (the local codegraph froze at 10/24 because `sourceDir` pointed at a nonexistent old directory, discovered only on 12/22), while the question is about "code just pushed, queryable immediately". grep is the only scheme where "whatever is on disk is what you can find". Any index-based enhancement is only an accelerator; conclusions still come from the live working tree.

### 3. Three hard caps bound context and time

3 tokens × 8 hits per token × 4KB per block. Measured ~1.3s for a 14-sub-repo whole-tree grep; tightened triggers plus caps make the cost acceptable. Hits are verbatim; for a full function the model uses `read_source_file` with a line range.

### 4. Single wiring point, no double run

`wiki_evidence.go` adds `prefetchBlock()` that folds stats + code pre-fetch into **one computation**; the three call sites (`evidenceMessages`, `AskAIWithEvidence`, `AskAIWithEvidenceStream`) each change just one function name; `groundingTail` keeps its signature. `toolHeader()` gains one line: when a `Live source hits` block is already present, read those lines directly instead of re-calling `grep_code`.

## Consequences

- **Asking about code no longer depends on the model's goodwill.** The server injects real hits into the system prompt first, shrinking the model's job from "operate grep_code correctly" to "read the hits out loud" — the same idea as ADR-0074's stats routing and the stats pre-fetch, so even a weak model gets it right.
- **Verified on a real machine.** Using the same backend code compiled into the app against the live database (read-only) for real project ID=37, the `FaceIdController` question produced an authoritative block with real paths and line numbers — exactly the symbol that previously "couldn't be found".
- **Only scoped questions are covered.** With no project context, code pre-fetch is skipped and the model still calls tools on its own; this is a hard constraint of whole-repo grep cost, not an omission.
- **The code grounding gate is second-version work.** ADR-0079's grounding gate currently only handles "does a stats number have evidence"; extending it to code assertions (the model says "symbol not found" while the pre-fetch block clearly has it) is prone to false flags, so it waits for a real case. Not done this round.
- **MCP tool surface, `CoreVersion` (2.6.0), and i18n are all unchanged**: pre-fetch only assembles a prompt inside the service, adds no external tool, and has no front-end copy.
- Cost: code-question system prompts are longer (bounded by the cap); the "code intent + symbol" double gate is heuristic and may miss broad questions without a symbol name (those still fall back to model-driven tool calls).
