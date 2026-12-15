<p align="center">
  <a href="https://github.com/sky-jiangcheng/cinder"><img src="build/icon.svg" width="96" alt="Cinder" /></a>
</p>

<h1 align="center">Cinder</h1>

<p align="center">
  <b>The local-first memory layer for AI coding agents.</b><br/>
  Stop agent amnesia. Your agents read code brilliantly, but forget decisions, gotchas, and next steps the moment the session ends.<br/>
  Cinder keeps that knowledge on your machine in SQLite, searchable and versioned,<br/>
  and hands it back to <i>any</i> agent in one tool call.
</p>

<p align="center">
  <b>Agent-neutral, protocol-neutral, account-free.</b><br/>
  Every coding agent that speaks MCP — Claude Code, Cursor, Codex, Copilot — reads and writes the same memory.<br/>
  Cinder is not a plugin bolted onto one harness: it is the neutral layer the agents share.<br/>
  No account, no cloud: the whole store is one SQLite file on your machine.<br/>
  Each IDE keeps its own session history inside its own ecosystem, so the cross-agent layer needs a neutral home of its own.
</p>

<p align="center">
  <b>Two products, one job each.</b><br/>
  Cinder Desktop is the <b>workbench</b> — browse, edit, <b>approve</b> and govern this memory.<br/>
  <a href="https://github.com/sky-jiangcheng/warden">Warden</a> is the <b>assistant</b> — a local copilot that reads this memory, chats about the project and runs commands over MCP.<br/>
  One shared local memory, one protocol, and <b>approval happens here, never there</b>.
</p>

<p align="center">
  <a href="https://github.com/sky-jiangcheng/cinder/releases"><img src="https://img.shields.io/github/v/release/sky-jiangcheng/cinder?color=6366f1" alt="Release" /></a>
  <a href="https://github.com/sky-jiangcheng/cinder/actions/workflows/ci.yml"><img src="https://github.com/sky-jiangcheng/cinder/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <a href="https://github.com/sky-jiangcheng/cinder/actions/workflows/install-smoke.yml"><img src="https://github.com/sky-jiangcheng/cinder/actions/workflows/install-smoke.yml/badge.svg" alt="Install smoke test" /></a>
  <img src="https://img.shields.io/badge/Platforms-macOS%20%7C%20Windows%20%7C%20Linux-111827" alt="macOS | Windows | Linux" />
  <img src="https://img.shields.io/badge/Agents-Claude%20Code%20%7C%20Cursor%20%7C%20Windsurf%20%7C%20VS%20Code-7c3aed" alt="Claude Code | Cursor | Windsurf | VS Code" />
  <img src="https://img.shields.io/badge/Storage-Local%20SQLite%20%2B%20FTS5%20%2B%20vec-003B57" alt="Local SQLite + FTS5 + vec" />
  <a href="./LICENSE"><img src="https://img.shields.io/github/license/sky-jiangcheng/cinder?color=22c55e" alt="MIT License" /></a>
</p>

<p align="center">
  English | <a href="README.zh-CN.md">简体中文</a> · <a href="https://sky-jiangcheng.github.io/cinder/">Documentation</a>
</p>

---

## 🎯 Why Cinder?

AI coding agents are revolutionizing development, but they suffer from **session amnesia** and **tool silos**. Cinder solves this at the local layer:

| The Problem Today | The Cinder Solution |
| :--- | :--- |
| 🔄 **Agent Amnesia & Silos**: Claude Code writes a handoff; Cursor has no clue tomorrow. Knowledge is trapped in private formats. | **Unified Cross-Agent Memory**: One local SQLite database accessible by Claude Code, Cursor, Windsurf, or custom scripts via standard MCP. |
| 💸 **Context Window Bloat**: Every session burns thousands of tokens re-explaining architecture, patterns, and historical gotchas. | **Instant Context Injection (`repotory_context`)**: Injects tech stack, gotchas, active todos, and the last handoff note in a single call. |
| 🔒 **Cloud & Privacy Risks**: Pushing internal codebases, architecture thoughts, and notes to third-party clouds risks data leakage. | **100% Local-First & Zero CGO**: Operates completely offline on your disk. Nothing leaves your machine unless you configure an external endpoint. |
| 🛡️ **Hallucination Pollution**: Autonomous agents silently write bad notes that poison future retrievals. | **Human-Gated Review Queue**: LLM-compiled wiki pages enter as *pending drafts*. You approve, reject, or merge them before they enter search. |

---

## 📦 Ecosystem & Product Matrix

Cinder is engineered as a modular local knowledge suite. Choose the artifact that matches your workflow:

| Artifact | Type | Description & Best For | Quick Access |
| :--- | :--- | :--- | :--- |
| **`cinder-mcp`** | 🤖 Standalone MCP Server | **Core agent memory engine.** Runs via stdio. Connects Claude Code, Cursor, Windsurf, and any MCP client to local memory with **zero desktop app required**. | `node scripts/repotory-init/index.mjs` |
| **Cinder Desktop** | 🖥️ Desktop Application | **Visual workspace & review hub.** Native single-file desktop app (Wails v2 + React 19) for macOS, Windows, and Linux. Browse notes, review LLM wiki drafts, explore repo metrics. | [Releases](https://github.com/sky-jiangcheng/cinder/releases) · `brew` · `scoop` |
| **IDE Extensions** | 🧩 VS Code & JetBrains | **In-editor lookup.** Search notes, todos, and project handoffs directly from your editor sidebar (VS Code / Cursor / Windsurf & IntelliJ family). | [VS Code Marketplace](https://marketplace.visualstudio.com/items?itemName=sky-jiangcheng.repotory-vscode) · JetBrains Plugins |
| **CLI & Headless** | ⚡ Automation & Daemon | **Automated capture & headless mode.** `repotory-capture` (auto-session hook), `cinder-server` (headless API), vector setup, and data integrity audit tools. | Included with install script |

---

## 🚀 Quick Start

### Option A — Connect Your AI Agents (Fastest, No GUI Required)

`cinder-mcp` is an independent stdio server that talks directly to your local database. Register it with Claude Code, Cursor, VS Code, and Windsurf in one command:

```bash
# 1. Install cinder-mcp (macOS / Linux)
curl -fsSL https://raw.githubusercontent.com/sky-jiangcheng/cinder/master/scripts/install.sh | bash

# 2. Register MCP with your installed agents, write the read-at-start /
#    hand-off-at-end instructions into AGENTS.md and CLAUDE.md, and install the
#    Claude Code SessionEnd hook
node scripts/repotory-init/index.mjs --with-instructions --with-hook

# Or register manually in Claude Code:
claude mcp add repotory -- "$(which cinder-mcp)"
```

Cinder writes a managed block into each collected project's `AGENTS.md` / `CLAUDE.md` so every AI session starts with the handoff protocol. A scan refreshes it automatically; to refresh **all** collected projects at once — including stores the desktop never opened, or blocks frozen by an older release:

```bash
cinder-capture refresh-agents
# refresh-agents: 12 collected project(s): 3 updated, 8 current, 1 skipped, 0 failed
```

The command ignores `agent_instructions_auto` (running it *is* the intent), touches only the marked region, and never rewrites your own text outside the markers. Same one-click action in the desktop dashboard (**Update agent files**).

### Option B — Install the Desktop App (GUI Workbench)

Prefer a visual dashboard, markdown note editor, and human review queue?

| Method | Command / Download |
| :--- | :--- |
| **One-Line Script (macOS / Linux)** | `curl -fsSL https://raw.githubusercontent.com/sky-jiangcheng/cinder/master/scripts/install.sh \| bash` |
| **One-Line Script (Windows)** | `iwr -useb https://raw.githubusercontent.com/sky-jiangcheng/cinder/master/scripts/install.ps1 \| iex` |
| **Direct Download** | [GitHub Releases](https://github.com/sky-jiangcheng/cinder/releases) — `Cinder-<version>-darwin-arm64.dmg` / `Cinder-<version>-linux-amd64.tar.gz` / `Cinder-<version>-windows-amd64.zip` |
| **Homebrew (macOS)** | `brew install --cask sky-jiangcheng/homebrew-repo/repotory` |
| **Scoop (Windows)** | `scoop install repo/repotory` |

> **macOS says it cannot verify "Cinder" on first launch?** Then that particular build was **not signed** — signing and notarisation happen in the release pipeline with an Apple Developer ID certificate, and a release produced without one is unsigned. An unsigned dmg downloaded by a browser is quarantined, so Gatekeeper refuses to start it. Any one of these gets past it: install with the one-line script above (`curl` writes no quarantine flag, so the app opens immediately) · right-click → **Open** · `xattr -dr com.apple.quarantine "/Applications/Cinder.app"`. To stop every build from showing this dialog, see [Signing and notarisation](docs/en/signing.md).
> **Do not use `sudo spctl --master-disable`** — that trades one app's problem for every app's protection.

First launch automatically seeds your scan roots (HOME on macOS/Linux; non-system drives on Windows). Hit **Rescan** on the dashboard and your knowledge base is immediately ready. Full walkthrough: [Getting Started](docs/en/getting-started.md).

---

## 🔄 The Cross-Agent Loop

Three tool calls at session boundaries ensure that every agent that comes after you reuses what the last one discovered:

```mermaid
flowchart TB
    SCAN["① repotory_scan<br/>first run · discover repos & bootstrap KB"] --> CTX["② repotory_context<br/>session start · full project context"]
    CTX --> WORK(["… AI Agent Works (Claude Code / Cursor / Windsurf) …"])
    WORK --> HAND["③ repotory_handoff<br/>session end · capture gotchas & next steps"]
    HAND -.->|"next session starts here (Any Agent!)"| CTX

    classDef entry fill:#eff6ff,stroke:#3b82f6,color:#1e3a5f
    classDef ctx fill:#f0fdf4,stroke:#22c55e,color:#14532d
    classDef rec fill:#fdf2f8,stroke:#ec4899,color:#831843
    class SCAN entry
    class CTX ctx
    class HAND rec
```

```text
Session Start  repotory_context({ project_name: "auth" })          # Stack, todos, gotchas, last handoff
During Work    repotory_notes_search({ query: "jwt expiry" })      # Retrieve verified project knowledge
Session End    repotory_handoff({ summary, gotchas, next_steps })  # Persist handoff for tomorrow's agent
```

The dashed line is the key: handoffs live in your local SQLite database, not in any agent's private memory. **Claude Code writes the handoff; Cursor reads it tomorrow.**

---

## ✨ Features

> Full feature matrix with tier definitions and ADR links: [docs/en/features-overview.md](docs/en/features-overview.md).

- **Knowledge Base (Core)** — Markdown notes with a `/` block editor, FTS5 trigram search, per-save version history with line-level diff, and global ⌘/Ctrl+K search.
- **AI-Ready Interfaces (Core)** — `cinder-mcp` (26 MCP tools), one-call `repotory_context` / `repotory_handoff`, llms.txt, 8 built-in memory importers (Claude, Codex, OpenCode, CodeBuddy, Cursor, OpenClaw, Hermes…), and data-integrity audit (`repotory_integrity`).
- **Knowledge Graph & LLM Wiki (Support, Human-Gated)** — Notes compile into wiki pages as *pending* drafts; review queue (approve, reject, merge); page versions; community summaries; hybrid semantic search with pluggable vector store (sqlite-vec default, Qdrant / Weaviate remote) — every LLM path is opt-in.
- **Built-in Backups (Core)** — Daily `VACUUM INTO` snapshots (on by default, 14 kept, 0600 permissions); restore is as simple as copying one file back.
- **Repository Mining (Core)** — README summary, tech stack (20+ manifest formats), language shares, dependencies, contributors, and activity cached per repository.
- **Dashboard & Metrics (Support)** — Goal ring, activity trends, git heatmap, repository starring, smart grouping, and theme switcher.
- **Agent Instruction Blocks (Core)** — a managed `repotory_*` block in every collected project's `AGENTS.md` / `CLAUDE.md`, so every agent reads the same handoff protocol. Refreshed on scan, plus a one-shot **Update agent files** button on the dashboard / `cinder-capture refresh-agents` for a store the desktop never opened (ADR-0081).

---

## 🧩 IDE Extensions

### VS Code / Cursor / Windsurf Extension

One VSIX covers VS Code, Cursor, and Windsurf as a lightweight client: commands call `cinder-mcp` over stdio and query the local knowledge base directly from your editor.

- Install directly from the [VS Code Marketplace](https://marketplace.visualstudio.com/items?itemName=sky-jiangcheng.repotory-vscode) or download the `.vsix` from [Releases](https://github.com/sky-jiangcheng/cinder/releases).
- Package from source:
  ```bash
  cd ide/vscode && npm install && npx @vscode/vsce package --no-dependencies
  code --install-extension repotory-vscode-*.vsix
  ```
  See [`ide/vscode/README.md`](ide/vscode/README.md) for details.

### JetBrains Plugin

Installs into the IntelliJ family (IDEA, PyCharm, GoLand, WebStorm) using platform APIs. A **Cinder** tool window that is a conversation console for notes, todos, and approved wiki pages — plus optional **code patches**: when an answer contains a fenced `diff`, an **Apply to editor** action writes it into unsaved editor buffers after confirmation (off by default, ADR-0080).

- Search for **Cinder** under **Settings | Plugins | Marketplace**, or download the plugin zip from [Releases](https://github.com/sky-jiangcheng/cinder/releases).
- Build from source:
  ```bash
  cd ide/jetbrains && gradle buildPlugin
  ```
  See [`ide/jetbrains/README.md`](ide/jetbrains/README.md) for details.

---

## 🛠️ Building from Source

Requirements: **Go 1.26+**, **Node.js 20+**, optional [Wails CLI](https://wails.io) v2.13+.

```bash
# Frontend build
cd web && npm install && npm run build && cd ..

# Build Desktop App & MCP Server
go build -ldflags "-s -w" -o repotory .
go build -o cinder-mcp ./cmd/mcp/
```

Dev mode: `wails dev` (desktop hot reload) or `bash scripts/dev.sh` (headless API on :18765 + Vite on :5173).

```bash
go test ./...            # Full Go test suite
cd web && npm test       # Vitest suite
cd web && npm run lint   # ESLint
```

---

## 🗂️ Project Layout

```
main.go            # Wails entry: DB init, scan-root seeding, window & security headers
internal/          # app · service (core business logic shared by Desktop, CLI, and MCP) · db · domain
                   # core/git · core/plugin · importers · graph · integrity · stats · knowledge
                   # scanner · grouper · platform · version · diff
cmd/mcp/           # MCP stdio server (AI execution interface & self-check tools)
cmd/server/        # Headless HTTP API daemon (browser mode & CI smoke tests)
web/src/           # React 19 + TypeScript: api · hooks · pages · components · locales · styles
```

Architecture flows: [Architecture](docs/en/architecture.md) · Architecture Decision Records: [ADRs](docs/en/adr/index.md).

---

## 🏷️ Naming Layers

Brand display and machine identifiers are deliberately separated layers:

| Layer | Value | Used for |
| :--- | :--- | :--- |
| **Brand (display)** | `Cinder` | `productName`, in-app logo, documentation, and UI copy |
| **Downloadable artifacts** | `Cinder-<version>-<target>` / `cinder-mcp-…` / `cinder-capture-…` / `cinder-server-…` | Release asset names — every file says which build it is |
| **Binaries** | `cinder` / `cinder-mcp` / `cinder-capture` / `cinder-server` | What `which` finds. The pre-rename names `repotory*` are still installed as symlinks (Windows: copies / Scoop shims) so existing client configs keep working — `repotory-capture` is the name the SessionEnd hook calls |
| **Repo & package identifier** | `repotory` | GitHub repo name, Go module name, npm package names, docs site URL |
| **Frozen identifiers** | `repotory` | User data directory, `repotory.db`, MCP tool prefix `repotory_*`, plugin ids, cask/bucket tokens, DB sentinel |

Data directories and MCP tool names are external contracts with AI clients — when contributing, please preserve the frozen identifiers. Binary names are NOT in that list any more: they were renamed once, with a compatibility alias that ships with every install (ADR-0049 补注).

---

## 📖 Documentation

English documentation is the primary reference; the [Chinese manual](https://sky-jiangcheng.github.io/cinder/zh/) mirrors it.

| Document | Contents |
| :--- | :--- |
| [Features Overview](docs/en/features-overview.md) | Full feature tables: every capability, its tier, and the ADR behind it |
| [Getting Started](docs/en/getting-started.md) | Install, first-run setup, repository scanning |
| [Data & Backup](docs/en/data-management.md) | Backup, migrating machines, reset & uninstall |
| [Features](docs/en/features/knowledge.md) | Knowledge base, dashboard, project detail, settings, command palette |
| [Knowledge Sources](docs/en/plugins/overview.md) | Built-in memory importers, events, per-source behavior |
| [AI Integration](docs/en/features/ai-integration.md) | CLI, MCP server, llms.txt |
| [API Reference](docs/en/api/reference.md) | Wails binding surface contract + OpenAPI |
| [Architecture](docs/en/architecture.md) | Layering, data flows, key architectural decisions |
| [Troubleshooting](docs/en/troubleshooting.md) | FAQ and log paths |
| [SKILL.md](SKILL.md) | Capability card for AI agents |
| [TODO.md](TODO.md) | Known issues and roadmap |

[Online Documentation](https://sky-jiangcheng.github.io/cinder/) (auto-deployed from master).

---

## 🤝 Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for full conventions. Quick check before submitting PRs:

```bash
go test ./...
cd web && npm test && npm run build
node scripts/check-docs-mirror.mjs
node scripts/check-i18n-keys.mjs
```

---

## 📄 License

[MIT](LICENSE) © 2026-present [sky-jiangcheng](https://github.com/sky-jiangcheng) and Cinder contributors.
Cinder is free for personal and commercial use under the MIT License. The `Cinder` name and logo remain trademarks of the project.
