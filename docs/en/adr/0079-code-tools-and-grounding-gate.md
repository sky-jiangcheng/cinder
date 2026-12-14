# ADR-0079: The conversation can read source code, and an ungrounded answer says so

- **Status**: Accepted (2026-12-04)
- **Date**: 2026-12-04
- **Related**: ADR-0040 (an unscoped ask still gets orientation; handoffs enter the evidence layer), ADR-0036 (the IDE chat console), ADR-0065 (moat and human review as the default shape)

## Background

Two failures surfaced in the same place: **the model answered, but the answer had no ground.**

### One: the answer lives in the code, and the tool face has no code

The user's actual question was "why was the translation-document generation removed from `createCbVirtualCustomer`". The answer lives in the code — some commit deleted a call, and the comment may still carry the reason. But the conversation's tool face only had knowledge-base search (`search_notes` / `wiki_search`), which searches **conclusions people wrote down**, not the code itself.

The result is a reproducible spin: the model searches notes → no relevant hit → rephrases and searches again → still nothing → the round cap (5) runs out → it is forced into a text-only turn → it cannot answer, or worse, **it composes something plausible from the project name and general knowledge**.

This is not the model failing to try. The tool face is missing an entire family. The knowledge base answers "what did we think at the time"; the code answers "what is true now". Neither substitutes for the other.

### Two: an ungrounded answer reads exactly like a grounded one

The second failure is subtler: the model answers "35 commits yesterday". The number is invented, yet **the formatting, the tone and the certainty all match a real one**. The reader has no signal that separates this answer from one backed by git.

Cinder already had one line of defence: `ai_stats_prefetch.go` runs git **itself** when a question looks like it wants statistics, drops the live numbers into the system prompt, and downgrades the model's job from "operate the tools" to "read the numbers out loud". That works for "how many commits yesterday".

It does not cover two cases:

1. **The question does not look like a stats question** ("which contributors touched this repo" did not count in earlier versions), so the prefetch never fires;
2. **The model called a tool but called the wrong one** — for instance it called only `list_projects`, saw the project names, and then answered "there are 3 contributors".

In other words: the prefetch is a **server-side backstop**, and on the model-driven path the service previously **could not tell what had actually succeeded**.

## Decision

### One: register three source-reading tools, for the conversation only

Add `grep_code` / `read_source_file` / `list_repo_files` (`registerCodeTools` in `internal/service/aitools.go`):

| Tool | What it does | Cap |
|---|---|---|
| `grep_code` | Substring search across repository source, returns `path:line: text` | 50 hits |
| `read_source_file` | Reads one file's body with line numbers, supports `start_line`/`end_line` slices | 100KB per file, 2KB per line |
| `list_repo_files` | Lists the directory tree, skipping build output and dependency dirs | 200 entries |

None of the three caps is arbitrary: without a cap `grep_code` lets a broad pattern dump the whole tree into the context window; without one `read_source_file` is eaten by a minified JS bundle or a generated lockfile; **the per-line cap exists on its own** because minified source is "one line, 2 MB" — a file-size cap alone does not stop it; without one `list_repo_files` returns thousands of entries on a deep tree.

**The key boundary: registered only on the service-internal tool registry, never on the MCP tool face.** `CoreVersion` therefore stays at 2.6.0. The reasoning: these three tools serve **the conversation** (the server initiates the call and consumes the result), not external MCP clients as a contract. Exposing them would promise every MCP client "you may read arbitrary source", and that is a permission boundary that deserves its own deliberate decision rather than being carried out as a side effect.

The `repo_path` argument reuses `resolveStatsRepoPaths`, the same resolution the dashboard stats tools use — pass one repository, or pass a directory containing several. Both tool families must agree on what "a repository or a directory of repositories" means, otherwise the same path would point at different files depending on which question is asked.

### Two: the grounding gate annotates, never rewrites

Add `internal/service/ai_grounding.go`. Four conditions must hold **at once** before it annotates:

1. The question looks measurement-shaped (`looksLikeStatsQuestion`, sharing the marker and negative lists with the prefetch);
2. This ask produced no live measurement block (no `Live measurements` in `prefetchBlock`);
3. No measurement tool ran successfully this ask;
4. The answer actually asserts facts (contains a digit, or ≥2 list items).

When all four hold, it appends an `UNVERIFIED:` note to the tail of the answer. It **does not modify the answer body, does not block the reply, does not retry.**

Why annotate rather than refuse: refusing turns "possibly useful but ungrounded" into "no answer", and a reader can often take a direction from an ungrounded answer and ask a better follow-up. Annotating keeps the information while handing the reader the fact that it is ungrounded. This is the same orientation as ADR-0065's "human review as the default shape" — **the system does not decide for the person, but it must let the person know what they are looking at**.

Condition 4 is deliberate noise reduction: an honest "this repository has never been scanned, no data" contains neither a digit nor a roster, so it is excluded for free, with no separate list of disclaimer phrasings to maintain.

### Three: keep the measurement-tool list narrow

`measurementTools` contains only the tools that truly read git: `query_daily_stats` / `query_project_stats` / `get_recent_commits` / `get_heatmap` / `get_project_stats` / `get_project_overview`.

**`list_projects` is not in it**, even though it also queries the database. It answers "which projects exist", not "how many commits" — counting it as grounding would let a call that only looked at project names mark "commits yesterday" as verified, which is worse than not annotating at all.

### Four: let the service learn which tools actually succeeded

Previously `aitools.Ask` / `AskStream` took a `*Registry`, so the service could not observe call outcomes. Change it to a minimal interface:

```go
type Caller interface {
    Call(ctx context.Context, name, args string) (any, error)
}
```

`*Registry` satisfies it directly, so every existing call site passes through unchanged; the service wraps it in a `recordingCaller` that records a name only when `err == nil`. The interface has exactly one method so that a wrapper can slip in — not for abstraction's sake. It has no second implementation and needs none.

At the same time, compute the stats prefetch block **once**: `evidenceMessages` used to call `prefetchStatsBlock` internally, but the gate also needs to know whether a live block exists. It becomes `evidenceMessagesWithPrefetch`, taking the already-computed block so the gate reuses the same value — otherwise one ask would run the git sweep twice. `evidenceMessages` keeps its old signature for tests and callers that only want the message list.

### Five: give both IDE panels three "How to continue" exits

When the model produces no usable answer, the panel offers three buttons under that turn:

- **Read the source code** — reroute to the source-reading tool family;
- **Answer from code statistics** — reroute to the stats tool family;
- **Add context & continue** — put the question back in the composer so the reader can add context.

The three exits map to three failure causes: the answer is in the code (the tool was not wired), the answer is in the numbers (the tool was not wired), the answer is in the user's head (context is missing). Both VSCode and JetBrains use the same structure, wording and trigger condition; the options appear **only when the answer is empty or unusable** — otherwise every turn would carry a row of buttons and the panel would become a toolbox.

### Six: attach metadata to every listed repository, stamped with its age

`contextBlock` used to attach mined metadata (tech stack / languages / contributors / README excerpt) to the first repository only. Ask about the second one and the model saw a bare path.

Now every listed repository carries its own metadata, **capped at 5** (growing the prompt linearly with the repository count is a bad trade). Each entry carries its `last scanned` timestamp; never-scanned repositories say `never scanned`.

That label is itself a decision: **"never scanned" is not "no activity"**. Left unlabelled, the model reads the missing metadata as "this repository is quiet".

## Consequences

**Gained**:

- "Why is this code written this way" moves from "cannot answer" to "can answer", and the answer can point at a specific file and line.
- An ungrounded measurement answer **says so itself**. Readers need not know `ai_stats_prefetch` exists to tell which numbers were looked up.
- The service can, for the first time, observe what the model actually succeeded with — an interface for any future "is this grounded" judgement.

**Paid**:

- **Longer prompts.** Up to 5 metadata blocks plus three new tool schemas (about 1.5KB). A certain cost, buying "the model need not rely on its own goodwill to call a tool".
- **The gate will produce false positives.** The markers are substring matches; questions like "how do I write a commit record" are retired by negatives on the Cinder side, but not exhaustively. The Warden side (the separate repository) had no negatives at all, so `MEASURE_INTENT_NEGATIVES` was added there in the same batch — a write request ("commit this for me") misread as a measurement question would hang an `UNVERIFIED` tail on a perfectly normal answer, and that is not conservatism, it is a bug.
- **Three new consumers of the context budget.** 50 `grep_code` hits on a broad pattern can still crowd out other evidence; the caps turn "runaway" into "large", not into "always appropriate".
- **The `Caller` interface is an indirection.** It has one implementation today and its whole value is that a wrapper can slip in. If recording is ever no longer needed, that layer should be deleted rather than kept.

**Explicitly not done**:

- The MCP tool face is untouched and `CoreVersion` does not move (still 2.6.0).
- No schema change, no new tables.
- No rewriting of answers, no second generation pass.
- "Read source" is not turned into a general code browser — these three tools answer questions in a conversation, not browse code for an IDE (the IDE has its own editor).
