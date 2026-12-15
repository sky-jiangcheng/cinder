# ADR-0080: The JetBrains plugin grows from a read-only console into an opt-in patch applier

- **Status**: Accepted (2026-12-14)
- **Date**: 2026-12-14
- **Related**: ADR-0027 (the JetBrains plugin's charter: "no compiling user code, no loading the project JDK"), ADR-0035 (MCP as the main channel), ADR-0065 / 0073 (human review by default), ADR-0079 (the three source-reading tools, which deliberately stop short of a general code browser)

## Background

Findings, verified one by one on 2026-12-14:

- The plugin side (`ide/jetbrains`) had no code-writing ability at all: `plugin.xml` declared only `com.intellij.modules.platform`; `WriteCommandAction`, `Document`, `VirtualFile` and `FileEditorManager` were never used. Its only editor interaction was opening a virtual note draft for a human to review and save manually (AI Tidy).
- On the server side, `grep_code` / `read_source_file` / `list_repo_files` (ADR-0079) already let the conversation read source and cite file:line. The three tools deliberately stay off the MCP tool face; all 12 `writerapi` methods write SQLite records, all git commands are read-only, and `go.mod` has no diff/patch library — **server-side source writing has zero infrastructure** (L4).
- Answers are plain Markdown, so after reading source the model can simply write a fenced `diff` block into its answer. Wiring that block into IntelliJ's editor needs only platform APIs (`WriteCommandAction` / `Document` / `LocalFileSystem` / `FileEditorManager`), all present since `sinceBuild=242`. **The only hard technical risk is backward-compatibility verification, not whether the capability exists.**

Of the four options, we chose **L3: the plugin applies the patch to the editor in one action**. L2 (patch text only, copied by hand) leaves the last step outside the IDE. L4 (server writes files / an MCP `apply_patch` tool) would commit every MCP client to an arbitrary-file write permission that needs its own design — the opposite of ADR-0079, where even arbitrary source reading was deliberately withheld.

## Decision

### 1. The write happens in the plugin, never on the server

No new server tool, no `CoreVersion` bump, no patch library, no git write command. The patch is a fenced `diff` / `patch` code block the model writes into its answer; the plugin parses it and applies it to the editor. The MCP contract is unchanged (ADR-0035's single execution interface stands).

### 2. Core logic is separate from platform writing

Two new files:

| File | Responsibility | Tests |
|---|---|---|
| `PatchText.kt` | Pure Kotlin: extract the diff block, parse unified diff, validate paths and hunk counts, match context strictly at old-file coordinates and produce the new text | `PatchTextTest.kt`, no IDE dependency |
| `PatchApplier.kt` | The only place touching platform APIs: resolve the project root, load the `Document`, write once via `WriteCommandAction`, open the editor, aggregate failures | Verified by the IDE itself |

The reason matches ADR-0035: a rule that can only be checked inside a running IDE is effectively unchecked. "Is this patch valid" and "what does the text become after applying it" must be pure functions testable without an IDE.

### 3. Write, never save

`WriteCommandAction` writes the in-memory `Document`. It **does not call `FileDocumentManager.saveDocument`, does not touch disk, does not touch git**. The result is an ordinary unsaved change: a human can review it line by line and Save, or Undo it in one step. This turns ADR-0065 / 0073's "human review by default" from a slogan into a mechanism — the system's write stops here; commit authority stays with the human.

### 4. Permission boundary: four gates, none optional

| Gate | Rule |
|---|---|
| Settings switch | `Settings → Tools → Cinder → Code edits (opt-in)`, **off** by default. When off, the answer shows only "Patch detected — code edits are off" with a link to settings; the apply action is not rendered at all |
| Confirmation dialog | Even with the switch on, every apply opens a Yes/No dialog listing **each file path and its +/− line counts**, explicitly stating "unsaved editor buffers, nothing written to disk by Cinder" |
| Path boundary | Only relative paths with `a/` / `b/` prefixes; reject absolute paths, backslashes, drive letters and `.` / `..` segments; after `canonicalFile` resolves symlinks/junctions the path must still be inside `project.basePath`; exclude `.git` / `.idea` / `node_modules` / `build` / `out` / `dist` / `target` |
| Patch strictness | Hunk line counts must match the header; context must match line-for-line at old-file coordinates; any mismatch rejects the whole patch — no fuzzy search, no partial application; no file creation/deletion (`--- /dev/null` / `+++ /dev/null`); hard caps on size and lines (512KB block, 2MB file, 4KB line, 200 hunks per file, 2000 lines per hunk, 32 files max) |

Gates 3 and 4 are non-bypassable: the confirmation dialog decides whether to write; it cannot make an out-of-bounds or malformed patch writable.

### 5. Amending ADR-0027

ADR-0027's statement that the plugin is a thin shell declaring only `com.intellij.modules.platform` still holds — `WriteCommandAction` / `Document` / `LocalFileSystem` / `FileEditorManager` are **all platform APIs**; no new `<depends>`, no product-specific dependency, no build-target change. "No compiling user code, no loading the project JDK" also still holds: the plugin only edits text, it never compiles or parses PSI.

What changes is the product positioning: from a read-only conversation console to an **optional code patch applier**. This falls inside ADR-0027's explicit reservation ("sub-plans that violate thin-client discipline do not enter the MVP" targets logic duplication, not use of platform APIs): patch parsing and writing duplicate no server logic — the server has no such logic.

## Consequences

**Gained:**

- "Have Cinder change this code" goes from copy-paste to two clicks (confirm + apply), with the result landing in editor buffers where it can be reviewed and undone.
- Zero change to the server contract; the VS Code extension, desktop app and agents are unaffected.
- Backward compatibility is backed by Plugin Verifier against **IDEA CE 2024.2 (the declared `sinceBuild` floor)**; all APIs are in the platform layer present in 242, so `sinceBuild=242` stays. Verification found and fixed a **pre-existing** real defect: `RepotoryMcp.pluginVersion()` compiled through `PluginId.getId` referenced a `PluginId.Companion` that does not exist on 242 (`NoSuchFieldError`); switching to `getPluginByClassName` + `getPlugin` made 242 report Compatible. We also found that declaring two IDE targets makes Gradle conflict resolution verify only 252, so the verification target is pinned to the stricter 242 floor.

**Cost:**

- One more Kotlin file pair in `ide/jetbrains` (~500 lines including tests); the doubled maintenance surface is knowingly accepted under ADR-0027.
- A hand-written unified diff parser. It covers the common standard git diff forms (fenced blocks, `---`/`+++`, `@@` headers, ` ` / `+` / `-` / `\` lines) and deliberately excludes binary patches, renames, file creation/deletion and fuzzy matching; these limits are pinned in tests.
- One apply is a single Undo step across all target files — an atomic action; individual files cannot be undone separately.

**Explicitly not done:**

- No MCP tool-face change; `CoreVersion` stays 2.6.0.
- No server-side disk writes, no git calls, no patch engine.
- No L4 (server writes files / MCP `write_file` / `apply_patch`) — that needs a separately designed cross-client write-permission boundary.
- The VS Code extension is not expanded in this round; its webview has no IntelliJ `Document` / `WriteCommandAction`, so it needs its own ADR.
