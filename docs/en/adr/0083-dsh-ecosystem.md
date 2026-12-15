# ADR-0083: DSH (DeepSeek Harness) ecosystem integration and agentinit's DSH registration

- **Status**: Accepted (2026-12-15)
- **Date**: 2026-12-15
- **Related**: ADR-0066 (SessionStart/End hook), ADR-0043 (instruction blocks), ADR-0058 (single writer), dsh-plugin-repotory/README (plugin and headless server)

## Background

Cinder's agent ecosystem has five integration lines: project instruction blocks (the AGENTS.md managed block), session import (importers/agents), MCP server registration (agentinit), the DSH tool plugin (dsh-plugin-repotory + headless server), and the Claude-specific hook. DSH already had code in two of them — session import (parseDSH) and the plugin itself — but agentinit did not know DSH: the desktop "Connect AI clients" list had no entry for it, and the MCP registration surface never covered it.

The fundamental difference between DSH and the other four clients: **it has no MCP configuration file**. Its extension point is the cordis plugin system — `~/.dsh/profiles/<profile>/cordis.patch.yml` is the officially declared user-edit layer ("Edit cordis.patch.yml, not this file"), and plugins load a TypeScript entry by absolute path through an `insert` entry, with no build step.

## Decision

1. **The registration surface is an insert entry in cordis.patch.yml**, not an invented config. agentinit's DSH branch appends to each profile (`~/.dsh/profiles/<name>/`, a cordis.yml marks the profile root):

   ```yaml
   - insert:
     - id: repotory
       name: '<plugin dir>/src/index.ts'
   ```

2. **The merge is a text-level append, not a YAML round-trip**. The patch file is a hand-edited document that may carry comments and `!!js` expressions; parse-and-rewrite would silently drop both. The idempotency key is the literal `id: repotory`: present means unchanged — an entry the user pointed at another path belongs to them and is not moved.
3. **The plugin reuses the dsh-plugin-repotory repo version with zero logic copied**. agentinit does not generate an inline plugin (a generated one cannot resolve `@deepseek-ai/dsh-tools` without dependency resolution, and it would be a third implementation of the same thing). Plugin directory sources: `Options.DSHPluginDir` → the `REPOTORY_DSH_PLUGIN_DIR` env var; when both are empty and profiles actually remain to register, fail with guidance (when everything is already registered, report unchanged rather than failing over the missing path).
4. **The service lifecycle reuses the plugin's existing auto-start contract**: when `REPOTORY_SERVER_BIN` points at `cinder-server` (headless, 127.0.0.1, default port 18765), the plugin spawns and supervises it; DSH launched from the GUI inherits the variable via `launchctl setenv`. Fixed in passing: the plugin's spawn-argument bug (it passed a positional `server` argument, which stops Go flag parsing, so `--port` was silently dropped).
5. **unregister deletes only its own format block** (the comment header + `"- insert:"` with `id: repotory` within the next two lines); everything else is preserved byte for byte, and hand-installed entries are reported as untouched.

## Verification (full chain on this machine, 2026-12-15)

- Headless server smoke across all three endpoints (health / search / ai_context).
- `cinder-capture --agent dsh --cwd <project>` produced handoff note 290 from a real DSH session (forwarded through the ADR-0058 writer) — parseDSH's first success against a real session; the "written against the event schema" reservation is withdrawn.
- Four agentinit tests pin the text-level contract: register / idempotent / unregister / no-path guidance.

## Consequences

- The desktop "Connect AI clients" list gains DSH automatically (the list ships from `AllClients`); the CLI `init`/`unregister` paths get it in step.
- DSH gets three model-visible tools (ai_context / repo_overview / search) plus the AGENTS.md memory-layer guidance; session capture closes the loop on both ends.
- Cost: DSH registration carries one more external dependency than MCP clients (the plugin directory path); when unconfigured it fails explicitly instead of silently skipping, per the "registration does not guess" principle.
