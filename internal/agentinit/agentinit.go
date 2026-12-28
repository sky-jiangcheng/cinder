// Package agentinit registers Cinder's MCP server with the AI clients a
// user actually runs — Claude Code, Cursor, VS Code, Windsurf — and installs
// the Claude Code session hooks: SessionEnd writes the handoff note when a
// session ends, SessionStart injects the memory brief when one begins
// (ADR-0066).
//
// Why there is a Go twin of ide/vscode/repotory-init/index.mjs. That script is
// the terminal path: it runs where node already is (the VS Code extension
// shells out to it). The desktop app has no node — it is one self-contained
// binary — so the button that makes "click once, the agent sees the memory"
// possible needs the same wiring in Go.
//
// Two implementations of one wire format drift, and the drift shows up as
// "the button said it registered, but Claude Code does not see repotory".
// So both are pinned to the same golden fixture
// (testdata/contract.json): the Go test compares its own output against it,
// and scripts/check-agent-init-contract.mjs runs the mjs and compares the
// same fixture. Change one side and the other side's check goes red.
package agentinit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// ServerName is the key the MCP server is registered under. Frozen: it
	// matches the tool prefix every client already knows.
	ServerName = "repotory"
	// BackupSuffix is appended to a config file before it is overwritten, so a
	// hand-written config is never lost to a registration.
	BackupSuffix = ".repotory-init.bak"
	// HookScriptRel is the hook script path relative to the project directory.
	// Forward slashes on every platform: the path ends up inside a shell
	// command string, and the mjs used to build it with path.join, which
	// produced backslashes on Windows — the one place the two
	// implementations could disagree about the same file.
	HookScriptRel = ".claude/hooks/repotory-handoff.sh"
	// BriefHookScriptRel is the SessionStart brief hook (ADR-0066), same
	// forward-slash rule as HookScriptRel.
	BriefHookScriptRel = ".claude/hooks/repotory-brief.sh"
	// HookSettingsRel is Claude Code's settings file, relative to the project
	// directory.
	HookSettingsRel = ".claude/settings.json"
)

// Client is one AI client that can host the MCP server.
type Client string

const (
	ClientClaude   Client = "claude"
	ClientCursor   Client = "cursor"
	ClientVSCode   Client = "vscode"
	ClientWindsurf Client = "windsurf"
	ClientDSH      Client = "dsh"
)

// AllClients is the set the CLI registers by default. The desktop app lets the
// user pick, because each of these files lands in the user's project (or, for
// Windsurf, in their home directory) and that is not a decision to make for
// them.
var AllClients = []Client{ClientClaude, ClientCursor, ClientVSCode, ClientWindsurf, ClientDSH}

// ParseClient validates one client name. The frontend sends strings, so the
// set is checked here rather than trusted.
func ParseClient(name string) (Client, error) {
	c := Client(strings.ToLower(strings.TrimSpace(name)))
	switch c {
	case ClientClaude, ClientCursor, ClientVSCode, ClientWindsurf, ClientDSH:
		return c, nil
	}
	return "", fmt.Errorf("unknown AI client %q (known: claude, cursor, vscode, windsurf, dsh)", name)
}

// Status is what happened to one file.
type Status string

const (
	StatusCreated   Status = "created"
	StatusUpdated   Status = "updated"
	StatusUnchanged Status = "unchanged"
	StatusFailed    Status = "failed"
)

// FileResult reports one file the registration touched.
type FileResult struct {
	Client Client `json:"client"`
	Path   string `json:"path"`
	Status Status `json:"status"`
	// Note carries the detail a status cannot: the backup path, or the reason
	// a file failed.
	Note string `json:"note,omitempty"`
}

// Report is the machine-readable outcome of a registration. The frontend
// renders it; it never assembles sentences about what happened, because the
// backend does not know the user's language.
type Report struct {
	// Binary is the resolved repotory-mcp path that was registered.
	Binary string `json:"binary"`
	// Files are the client config files, one per registered client.
	Files []FileResult `json:"files"`
	// Hook is the installed SessionEnd hook script (nil when not requested).
	Hook *FileResult `json:"hook,omitempty"`
	// BriefHook is the installed SessionStart brief hook script (ADR-0066;
	// nil when not requested).
	BriefHook *FileResult `json:"brief_hook,omitempty"`
	// HookSettings is the .claude/settings.json entry that points at the hooks.
	HookSettings *FileResult `json:"hook_settings,omitempty"`
	// Instructions lists the project instruction files the managed block was
	// written to, one entry per file (ADR-0043). nil when not requested.
	Instructions []FileResult `json:"instructions,omitempty"`
	// Warnings collects per-file failures. A registration that half-succeeded
	// is reported, not hidden behind one boolean.
	Warnings []string `json:"warnings,omitempty"`
}

// Options is one registration request.
type Options struct {
	// TargetDir is the project directory the client-local config files land
	// in. Required.
	TargetDir string
	// HomeDir overrides the user's home directory, where the Windsurf config
	// lives. Empty means the real home; tests set it to a temp dir.
	HomeDir string
	// BinPath is the MCP server binary to register. Empty means "detect".
	BinPath string
	// Clients selects which clients to register. Empty means all of them.
	Clients []Client
	// WithHook installs the Claude Code session hooks: the SessionEnd handoff
	// capture and the SessionStart memory brief (ADR-0066). They are one
	// decision — the closed memory loop — not two flags.
	WithHook bool
	// WithInstructions writes the managed repotory_* instruction block into the
	// project's instruction files (AGENTS.md, CLAUDE.md) — ADR-0043. The zero
	// value is deliberately NOT the default here: this field is set explicitly
	// by every caller (service.SetupAgentClients passes the user's checkbox),
	// because writing into the user's own tracked files is not a decision to
	// make for them.
	WithInstructions bool
	// DSHPluginDir points at the dsh-plugin-repotory checkout whose
	// src/index.ts the DSH registration loads through the profile's
	// cordis.patch.yml. Resolution order: this option, REPOTORY_DSH_PLUGIN_DIR,
	// then a verified dsh-plugin-repotory/src/index.ts beside the running binary
	// or working directory. An explicit/env value is never silently replaced;
	// when none is found the DSH branch reports user-facing guidance.
	DSHPluginDir string
	// InstructionsOnly narrows the registration to the instruction block alone:
	// no client config files, no hook, and — the point — no dependency on the
	// repotory-mcp binary being installed. It backs the collected-project
	// checklist (ADR-0054's successor flow): a project missing its
	// AGENTS.md/CLAUDE.md block can be topped up with one click even on a
	// machine where the MCP binary has never been installed, because writing a
	// Markdown block has nothing to do with serving MCP. WithHook is ignored in
	// this mode (the hook is the Claude-specific automation half, a different
	// decision the full setup dialog owns).
	InstructionsOnly bool
}

// ErrBinaryNotFound means the repotory-mcp binary is not on this machine. The
// caller shows the install guidance; the registration itself is not possible.
var ErrBinaryNotFound = errors.New("cinder-mcp binary not found")

// Register writes the client configuration for one project directory and
// returns what it did.
//
// A failure on one file does not abort the others: a project directory the
// user cannot write to should not stop the global Windsurf registration. The
// failure is reported as a warning so the UI can say which client did not
// make it.
func Register(opts Options) (*Report, error) {
	target := strings.TrimSpace(opts.TargetDir)
	if target == "" {
		return nil, errors.New("target directory is required")
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("target directory %s: %w", abs, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("target path %s is not a directory", abs)
	}

	// InstructionsOnly writes Markdown into the project directory; it has no
	// use for the MCP binary, so a machine without repotory-mcp installed can
	// still top up a project's instruction files. Every other mode keeps the
	// hard dependency: a registration that writes .mcp.json pointing at a
	// binary that does not exist would manufacture the exact silent break the
	// binary check exists to prevent.
	var bin string
	if !opts.InstructionsOnly {
		b, err := FindBinary(opts.BinPath)
		if err != nil {
			return nil, err
		}
		bin = b
	}

	home := opts.HomeDir
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("cannot resolve the home directory: %w", err)
		}
		home = h
	}

	report := &Report{Binary: bin}
	if !opts.InstructionsOnly {
		clients := opts.Clients
		if len(clients) == 0 {
			clients = AllClients
		}
		// DSH has no MCP config file: its extension point is the cordis plugin
		// registry, and the plugin that serves it (dsh-plugin-repotory) lives
		// in a Cinder checkout, not next to the binaries. Explicit option >
		// env var > verified nearby checkout; nothing unverified is written.
		dshPluginDir := resolveDSHPluginDir(opts.DSHPluginDir)
		for _, c := range clients {
			res := registerClient(c, abs, home, bin, dshPluginDir)
			if res.Status == StatusFailed {
				report.Warnings = append(report.Warnings, res.Note)
			}
			report.Files = append(report.Files, res)
		}

		if opts.WithHook {
			hook, brief, settings, err := installHook(abs)
			if err != nil {
				report.Warnings = append(report.Warnings, err.Error())
			}
			if hook.Path != "" {
				report.Hook = &hook
			}
			if brief.Path != "" {
				report.BriefHook = &brief
			}
			if settings.Path != "" {
				report.HookSettings = &settings
			}
		}
	}

	if opts.WithInstructions {
		instr := installInstructions(abs)
		report.Instructions = instr
		for _, f := range instr {
			if f.Status == StatusFailed {
				report.Warnings = append(report.Warnings, f.Note)
			}
		}
	}
	return report, nil
}

// registerClient writes one client's config file.
func registerClient(c Client, targetDir, homeDir, bin, dshPluginDir string) FileResult {
	switch c {
	case ClientClaude:
		return writeMCPConfig(targetDir, ".mcp.json", "mcpServers", c, bin)
	case ClientCursor:
		return writeMCPConfig(targetDir, filepath.Join(".cursor", "mcp.json"), "mcpServers", c, bin)
	case ClientVSCode:
		return writeMCPConfig(targetDir, filepath.Join(".vscode", "mcp.json"), "servers", c, bin)
	case ClientWindsurf:
		return writeMCPConfig(homeDir, filepath.Join(".codeium", "windsurf", "mcp_config.json"), "mcpServers", c, bin)
	case ClientDSH:
		return registerDSH(homeDir, dshPluginDir)
	default:
		return FileResult{Client: c, Status: StatusFailed, Note: fmt.Sprintf("unknown AI client %q", c)}
	}
}

// resolveDSHPluginDir finds the dsh-plugin-repotory checkout the DSH patch
// should point at. Explicit option > env var > a verified nearby checkout.
// Discovery only ever returns a directory whose src/index.ts exists, and is
// bounded to the executable's and working directory's own parent (so a CLI
// launched from the repo root or one level below finds the checkout without
// walking arbitrary ancestor trees). An explicit/env value is returned as-is:
// a bad path stays a clear error instead of silently resolving elsewhere.
func resolveDSHPluginDir(explicit string) string {
	exe, _ := os.Executable()
	wd, _ := os.Getwd()
	return resolveDSHPluginDirFrom(explicit, exe, wd)
}

// resolveDSHPluginDirFrom is the testable core of the discovery logic.
func resolveDSHPluginDirFrom(explicit, exe, wd string) string {
	if v := strings.TrimSpace(explicit); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("REPOTORY_DSH_PLUGIN_DIR")); v != "" {
		return v
	}
	var roots []string
	appendRoots := func(dir string) {
		if dir == "" {
			return
		}
		roots = append(roots, dir)
		if parent := filepath.Dir(dir); parent != dir {
			roots = append(roots, parent)
		}
	}
	if exe != "" {
		appendRoots(filepath.Dir(exe))
		// Desktop bundle layout on macOS: executable is
		// <app>/Contents/MacOS/cinder, plugin is staged in
		// <app>/Contents/Resources/dsh-plugin-repotory by
		// scripts/stage-dsh-bundle.sh.
		macOSBundle := filepath.Join(filepath.Dir(exe), "..", "Resources", "dsh-plugin-repotory")
		if info, err := os.Stat(filepath.Join(macOSBundle, "src", "index.ts")); err == nil && !info.IsDir() {
			return macOSBundle
		}
	}
	if wd != "" {
		appendRoots(wd)
	}
	for _, root := range roots {
		candidate := filepath.Join(root, "dsh-plugin-repotory")
		if info, err := os.Stat(filepath.Join(candidate, "src", "index.ts")); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// dshPluginEntry is the cordis.patch.yml insert block the DSH registration
// writes. The `name` targets the plugin's TypeScript entry directly: dsh
// loads TypeScript natively and resolves the entry against its own runtime,
// so no build step is involved (README of dsh-plugin-repotory, 方式一).
func dshPluginEntry(pluginDir string) string {
	return "# Cinder 知识层插件（dsh-plugin-repotory）：把 Cinder 的项目上下文 / 概览 / 全文检索\n" +
		"# 三个工具暴露给 DSH。服务生命周期由插件托管（REPOTORY_SERVER_BIN 指向 cinder-server\n" +
		"# 时自启；未设置时需自行启动 headless 服务）。\n" +
		"- insert:\n" +
		"  - id: repotory\n" +
		"    name: '" + filepath.ToSlash(filepath.Join(pluginDir, "src", "index.ts")) + "'\n"
}

// dshPatchHeader is the file header written when a profile has no
// cordis.patch.yml yet — the same contract line dsh itself writes for a fresh
// profile, so the file looks native from birth.
const dshPatchHeader = `# Your patch layer for this dsh profile, applied after every bundle layer:
# a top-level YAML array of loader patch entries (id-targeted config
# overrides, disables, and insert lists; !!js expressions allowed).
`

// registerDSH appends the repotory plugin entry to every dsh profile's
// cordis.patch.yml (ADR-0083). Unlike the MCP-config clients, DSH has no
// per-project config: profiles live under ~/.dsh/profiles/<name>/ and every
// one of them gets the entry, because a user may run several profiles and
// "register" is not the place to guess which one they meant.
//
// The merge is deliberately TEXT-level, not YAML round-trip: patch files are
// user-edited documents that may carry comments and `!!js` expressions, and a
// parse-rewrite would silently drop both. Idempotence keys off the literal
// `id: repotory` marker: present means registered (whatever path it points
// at — an entry the user hand-pointed elsewhere is theirs, not ours to move).
func registerDSH(homeDir, pluginDir string) FileResult {
	res := FileResult{Client: ClientDSH}
	pluginDir = strings.TrimSpace(pluginDir)
	// The plugin dir is only needed when a profile actually lacks the entry:
	// a user who registered it by hand (possibly pointing elsewhere) must get
	// "unchanged", not a failed lookup for a path they never configured.
	var pluginErr string
	if pluginDir == "" {
		pluginErr = "DSH plugin not found: set REPOTORY_DSH_PLUGIN_DIR to a dsh-plugin-repotory " +
			"checkout (or run Cinder from the repository root), or install the plugin with `pnpm dsh plugin add`"
	} else if _, err := os.Stat(filepath.Join(pluginDir, "src", "index.ts")); err != nil {
		pluginErr = fmt.Sprintf("dsh plugin dir %s has no src/index.ts: %v", pluginDir, err)
	}
	profiles, err := dshProfileDirs(homeDir)
	if err != nil {
		res.Status = StatusFailed
		res.Note = err.Error()
		return res
	}
	if len(profiles) == 0 {
		res.Status = StatusFailed
		res.Note = fmt.Sprintf("no dsh profiles found under %s (expected <profile>/cordis.yml)",
			filepath.ToSlash(filepath.Join(homeDir, ".dsh", "profiles")))
		return res
	}

	block := dshPluginEntry(pluginDir)
	var notes []string
	var firstPath string
	changed, failed := 0, 0
	for _, patch := range profiles {
		if firstPath == "" {
			firstPath = patch
		}
		raw, err := os.ReadFile(patch)
		if err != nil && !os.IsNotExist(err) {
			notes = append(notes, filepath.Base(filepath.Dir(patch))+": read failed: "+err.Error())
			failed++
			continue
		}
		if strings.Contains(string(raw), "id: repotory") {
			notes = append(notes, filepath.Base(filepath.Dir(patch))+": already registered")
			continue
		}
		if pluginErr != "" {
			notes = append(notes, filepath.Base(filepath.Dir(patch))+": not registered — "+pluginErr)
			failed++
			continue
		}
		var out string
		if len(raw) == 0 {
			out = dshPatchHeader + "\n" + block
		} else {
			text := string(raw)
			if !strings.HasSuffix(text, "\n") {
				text += "\n"
			}
			out = text + "\n" + block
		}
		if err := writeWithBackup(patch, raw, []byte(out)); err != nil {
			notes = append(notes, filepath.Base(filepath.Dir(patch))+": "+err.Error())
			failed++
			continue
		}
		notes = append(notes, filepath.Base(filepath.Dir(patch))+": patched")
		changed++
	}
	res.Path = firstPath
	res.Note = strings.Join(notes, "; ")
	switch {
	case changed > 0:
		res.Status = StatusUpdated
	case failed > 0:
		res.Status = StatusFailed
	default:
		res.Status = StatusUnchanged
	}
	return res
}

// dshProfileDirs returns the cordis.patch.yml paths of every dsh profile under
// ~/.dsh/profiles — a directory counts as a profile when it holds cordis.yml,
// the profile root marker.
func dshProfileDirs(homeDir string) ([]string, error) {
	root := filepath.Join(homeDir, ".dsh", "profiles")
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("cannot read %s: %w", root, err)
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, e.Name(), "cordis.yml")); err != nil {
			continue // not a profile root
		}
		out = append(out, filepath.Join(root, e.Name(), "cordis.patch.yml"))
	}
	return out, nil
}

// serverEntry is the MCP server stanza. Field order is fixed by the struct so
// the written file reads command-first, like the mjs's object literal.
type serverEntry struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

// writeMCPConfig merges the repotory entry into a client config file.
//
// The merge keeps every other key the file already had — these are the user's
// config files, and a registration that dropped their other MCP servers would
// be a destructive side effect of a convenience action.
func writeMCPConfig(dir, rel, key string, c Client, bin string) FileResult {
	file := filepath.Join(dir, rel)
	res := FileResult{Client: c, Path: file}

	raw, err := os.ReadFile(file)
	existed := err == nil
	if err != nil && !os.IsNotExist(err) {
		res.Status = StatusFailed
		res.Note = fmt.Sprintf("cannot read %s: %v", file, err)
		return res
	}

	top := map[string]json.RawMessage{}
	if existed {
		if err := json.Unmarshal(raw, &top); err != nil {
			res.Status = StatusFailed
			res.Note = fmt.Sprintf("%s is not valid JSON (%v); fix or remove it first", file, err)
			return res
		}
	}

	servers := map[string]json.RawMessage{}
	if existing, ok := top[key]; ok {
		// A non-object value under the key is replaced rather than merged
		// into; the mjs does the same (it only merges plain objects).
		if err := json.Unmarshal(existing, &servers); err != nil {
			servers = map[string]json.RawMessage{}
		}
	}

	entry, err := json.Marshal(serverEntry{Command: bin, Args: []string{}})
	if err != nil {
		res.Status = StatusFailed
		res.Note = err.Error()
		return res
	}
	if prev, ok := servers[ServerName]; ok && jsonEqual(prev, entry) {
		res.Status = StatusUnchanged
		return res
	}
	servers[ServerName] = entry

	encoded, err := json.Marshal(servers)
	if err != nil {
		res.Status = StatusFailed
		res.Note = err.Error()
		return res
	}
	top[key] = encoded

	out, err := marshalJSON(top)
	if err != nil {
		res.Status = StatusFailed
		res.Note = err.Error()
		return res
	}
	if existed && bytes.Equal(raw, out) {
		res.Status = StatusUnchanged
		return res
	}

	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		res.Status = StatusFailed
		res.Note = fmt.Sprintf("cannot create %s: %v", filepath.Dir(file), err)
		return res
	}
	if existed {
		backup := file + BackupSuffix
		if err := os.WriteFile(backup, raw, 0o600); err != nil {
			res.Status = StatusFailed
			res.Note = fmt.Sprintf("cannot back up %s: %v", file, err)
			return res
		}
		res.Note = "backup: " + backup
	}
	if err := os.WriteFile(file, out, 0o644); err != nil {
		res.Status = StatusFailed
		res.Note = fmt.Sprintf("cannot write %s: %v", file, err)
		return res
	}
	if existed {
		res.Status = StatusUpdated
	} else {
		res.Status = StatusCreated
	}
	return res
}

// hookCommand is one command entry inside a Claude Code hook.
type hookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

// hookEntry is one SessionEnd entry: a list of commands to run.
type hookEntry struct {
	Hooks []hookCommand `json:"hooks"`
}

// hookScript is the SessionEnd hook. It asks Claude Code, at the end of a
// session, to write the handoff note — the "next agent can read what this one
// learned" step that makes the memory layer worth having.
//
// ADR-0054: two-tier path. The primary path (repotory-capture) reads the
// transcript directly and writes a handoff note without calling any model —
// zero credit, so it survives credit exhaustion. The fallback (claude -p)
// uses a model call for a more structured handoff, but costs credit and
// fails when credits are gone. The zero-credit path always wins.
//
// The bytes must match the mjs's HOOK_SCRIPT exactly; the contract check
// compares the sha256 of the two files.
const hookScript = `#!/bin/sh
# Cinder SessionEnd hook: write the handoff note when a session ends.
# Installed by repotory-init. Delete this file and the matching
# .claude/settings.json entry to uninstall.
# ADR-0054: zero-credit first, model-driven fallback.
cd "${CLAUDE_PROJECT_DIR:-$(dirname "$0")/../..}" || exit 0

# Primary path (ADR-0054): repotory-capture reads the transcript directly
# and writes a handoff note. Zero credit — survives credit exhaustion.
# Keep stdout/stderr visible: a failed capture must stay diagnosable.
# --strict makes a capture that wrote nothing (capture disabled, no
# matching project) exit non-zero, so a non-zero here falls through to the
# model-driven fallback below instead of reporting a silent success. Without
# it the hook would exit 0 on a capture that produced no note — the
# "installed but silent" failure this two-tier design exists to remove.
if command -v repotory-capture >/dev/null 2>&1 && repotory-capture --strict 2>&1; then
  exit 0
fi

# Fallback: model-driven structured handoff. Costs credit, but produces a
# more complete summary when credit is available.
command -v claude >/dev/null 2>&1 || exit 0
[ -f .mcp.json ] || exit 0
claude -p --mcp-config .mcp.json \
  'This session ended. Call repotory_handoff for the current project: a concise summary plus next_steps. If the project cannot be resolved, call repotory_context once first. Do nothing else.' \
  >/dev/null 2>&1 || true
`

// briefHookScript is the SessionStart hook (ADR-0066): it prints the memory
// brief — latest handoff, open todos, approved-page excerpts — and Claude
// Code adds SessionStart stdout to the new session's context. Zero model
// calls, read-only database access, and every failure path exits 0: the
// start of a session must never be broken or delayed by the memory layer.
// There is deliberately no model-driven fallback here (unlike SessionEnd):
// a `claude -p` call at session start would burn credit and block startup.
//
// The bytes must match the mjs's BRIEF_HOOK_SCRIPT exactly; the contract
// check compares the two files.
const briefHookScript = `#!/bin/sh
# Cinder SessionStart hook: inject the memory brief when a session starts.
# Installed by repotory-init. Delete this file and the matching
# .claude/settings.json entry to uninstall.
# ADR-0066: zero-model, read-only; a failure never breaks session start.
cd "${CLAUDE_PROJECT_DIR:-$(dirname "$0")/../..}" || exit 0

# repotory-capture --brief prints the compact project brief (latest handoff,
# open todos, approved-page excerpts). Claude Code adds SessionStart stdout
# to the session context. No model call, no database write. Keep stderr
# visible so a broken brief stays diagnosable; every failure exits 0.
command -v repotory-capture >/dev/null 2>&1 || exit 0
repotory-capture --brief || exit 0
`

// installHook writes both hook scripts and registers them in
// .claude/settings.json: SessionEnd (handoff capture) and SessionStart
// (memory brief). One flag, one closed loop.
func installHook(targetDir string) (FileResult, FileResult, FileResult, error) {
	hookRes := writeHookScriptFile(targetDir, HookScriptRel, hookScript)
	if hookRes.Status == StatusFailed {
		return hookRes, FileResult{}, FileResult{}, errors.New(hookRes.Note)
	}
	briefRes := writeHookScriptFile(targetDir, BriefHookScriptRel, briefHookScript)
	if briefRes.Status == StatusFailed {
		return hookRes, briefRes, FileResult{}, errors.New(briefRes.Note)
	}

	settingsRes, err := writeHookSettings(targetDir)
	if err != nil {
		return hookRes, briefRes, settingsRes, err
	}
	return hookRes, briefRes, settingsRes, nil
}

// writeHookScriptFile writes one hook script, backing up a differing existing
// file and reporting unchanged when the bytes already match.
func writeHookScriptFile(targetDir, rel, content string) FileResult {
	scriptPath := filepath.Join(targetDir, filepath.FromSlash(rel))
	res := FileResult{Client: ClientClaude, Path: scriptPath}

	if existing, err := os.ReadFile(scriptPath); err == nil {
		if string(existing) == content {
			res.Status = StatusUnchanged
		} else {
			if err := os.WriteFile(scriptPath+BackupSuffix, existing, 0o600); err != nil {
				res.Status = StatusFailed
				res.Note = fmt.Sprintf("cannot back up %s: %v", scriptPath, err)
			} else {
				if err := writeExecutable(scriptPath, []byte(content)); err != nil {
					res.Status = StatusFailed
					res.Note = fmt.Sprintf("cannot write %s: %v", scriptPath, err)
				} else {
					res.Status = StatusUpdated
					res.Note = "backup: " + scriptPath + BackupSuffix
				}
			}
		}
	} else if !os.IsNotExist(err) {
		res.Status = StatusFailed
		res.Note = fmt.Sprintf("cannot read %s: %v", scriptPath, err)
	} else {
		if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
			res.Status = StatusFailed
			res.Note = fmt.Sprintf("cannot create %s: %v", filepath.Dir(scriptPath), err)
		} else if err := writeExecutable(scriptPath, []byte(content)); err != nil {
			res.Status = StatusFailed
			res.Note = fmt.Sprintf("cannot write %s: %v", scriptPath, err)
		} else {
			res.Status = StatusCreated
		}
	}
	return res
}

// hookEvents is the event→script wiring, in the order entries are appended.
// Both implementations (Go and mjs) must register exactly these pairs.
var hookEvents = []struct{ event, scriptRel string }{
	{"SessionEnd", HookScriptRel},
	{"SessionStart", BriefHookScriptRel},
}

// writeHookSettings appends the SessionEnd and SessionStart entries to
// .claude/settings.json, skipping whichever is already there.
func writeHookSettings(targetDir string) (FileResult, error) {
	file := filepath.Join(targetDir, filepath.FromSlash(HookSettingsRel))
	res := FileResult{Client: ClientClaude, Path: file}

	raw, err := os.ReadFile(file)
	existed := err == nil
	if err != nil && !os.IsNotExist(err) {
		res.Status = StatusFailed
		res.Note = fmt.Sprintf("cannot read %s: %v", file, err)
		return res, errors.New(res.Note)
	}

	settings := map[string]json.RawMessage{}
	if existed {
		if err := json.Unmarshal(raw, &settings); err != nil {
			res.Status = StatusFailed
			res.Note = fmt.Sprintf("%s is not valid JSON (%v); fix or remove it first", file, err)
			return res, errors.New(res.Note)
		}
	}

	hooks := map[string]json.RawMessage{}
	if existing, ok := settings["hooks"]; ok {
		if err := json.Unmarshal(existing, &hooks); err != nil {
			hooks = map[string]json.RawMessage{}
		}
	}

	changed := false
	for _, ev := range hookEvents {
		command := `"$CLAUDE_PROJECT_DIR"/` + ev.scriptRel
		var entries []json.RawMessage
		if existing, ok := hooks[ev.event]; ok {
			if err := json.Unmarshal(existing, &entries); err != nil {
				entries = nil
			}
		}
		present := false
		for _, e := range entries {
			var entry hookEntry
			if err := json.Unmarshal(e, &entry); err != nil {
				continue
			}
			for _, h := range entry.Hooks {
				if strings.Contains(h.Command, ev.scriptRel) {
					present = true
				}
			}
		}
		if present {
			continue
		}
		added, err := json.Marshal(hookEntry{Hooks: []hookCommand{{Type: "command", Command: command}}})
		if err != nil {
			res.Status = StatusFailed
			res.Note = err.Error()
			return res, err
		}
		entries = append(entries, added)
		encodedEntries, err := json.Marshal(entries)
		if err != nil {
			res.Status = StatusFailed
			res.Note = err.Error()
			return res, err
		}
		hooks[ev.event] = encodedEntries
		changed = true
	}
	if !changed {
		res.Status = StatusUnchanged
		return res, nil
	}
	encodedHooks, err := json.Marshal(hooks)
	if err != nil {
		res.Status = StatusFailed
		res.Note = err.Error()
		return res, err
	}
	settings["hooks"] = encodedHooks

	out, err := marshalJSON(settings)
	if err != nil {
		res.Status = StatusFailed
		res.Note = err.Error()
		return res, err
	}
	if existed && bytes.Equal(raw, out) {
		res.Status = StatusUnchanged
		return res, nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		res.Status = StatusFailed
		res.Note = fmt.Sprintf("cannot create %s: %v", filepath.Dir(file), err)
		return res, errors.New(res.Note)
	}
	if existed {
		backup := file + BackupSuffix
		if err := os.WriteFile(backup, raw, 0o600); err != nil {
			res.Status = StatusFailed
			res.Note = fmt.Sprintf("cannot back up %s: %v", file, err)
			return res, errors.New(res.Note)
		}
		res.Note = "backup: " + backup
	}
	if err := os.WriteFile(file, out, 0o644); err != nil {
		res.Status = StatusFailed
		res.Note = fmt.Sprintf("cannot write %s: %v", file, err)
		return res, errors.New(res.Note)
	}
	if existed {
		res.Status = StatusUpdated
	} else {
		res.Status = StatusCreated
	}
	return res, nil
}

// writeExecutable writes a file and makes it executable. Windows has no
// executable bit, so the mode is set to best effort there.
func writeExecutable(path string, content []byte) error {
	if err := os.WriteFile(path, content, 0o755); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	return os.Chmod(path, 0o755)
}

// marshalJSON renders a value the way the mjs does: two-space indent, no HTML
// escaping, trailing newline.
func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// jsonEqual compares two JSON values by meaning, not by bytes: a config the
// user hand-wrote with the keys in another order is the same registration.
func jsonEqual(a, b json.RawMessage) bool {
	var av, bv any
	if err := json.Unmarshal(a, &av); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &bv); err != nil {
		return false
	}
	return jsonValueEqual(av, bv)
}

func jsonValueEqual(a, b any) bool {
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, v := range av {
			other, ok := bv[k]
			if !ok || !jsonValueEqual(v, other) {
				return false
			}
		}
		return true
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !jsonValueEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}

// binaryNames are the MCP server executable names on this platform, newest
// first. `cinder-mcp` is what this release builds; `repotory-mcp` is the
// pre-rename name that every install still carries as a symlink (ADR-0049
// 补注), so a machine that only has the old one keeps working.
func binaryNames() []string {
	if runtime.GOOS == "windows" {
		return []string{"cinder-mcp.exe", "repotory-mcp.exe"}
	}
	return []string{"cinder-mcp", "repotory-mcp"}
}

// binaryName is the preferred name, used where only one can be reported.
func binaryName() string { return binaryNames()[0] }

// FindBinary resolves the repotory-mcp executable to register.
//
// The order matters: an explicit path wins, then the env override, then PATH,
// then the directory the running executable lives in (the app and the MCP
// server ship in the same release, so this is where it is on a normal
// install), then the usual package-manager locations.
func FindBinary(explicit string) (string, error) {
	if explicit != "" {
		if _, err := os.Stat(explicit); err != nil {
			return "", fmt.Errorf("mcp binary %q does not exist", explicit)
		}
		return filepath.Abs(explicit)
	}
	if env := strings.TrimSpace(os.Getenv("REPOTORY_MCP_BIN")); env != "" {
		if _, err := os.Stat(env); err == nil {
			return filepath.Abs(env)
		}
	}
	for _, name := range binaryNames() {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	if exe, err := os.Executable(); err == nil {
		for _, name := range binaryNames() {
			sibling := filepath.Join(filepath.Dir(exe), name)
			if isExecutable(sibling) {
				return sibling, nil
			}
		}
	}
	for _, dir := range commonBinaryDirs() {
		for _, name := range binaryNames() {
			candidate := filepath.Join(dir, name)
			if isExecutable(candidate) {
				return candidate, nil
			}
		}
	}
	return "", ErrBinaryNotFound
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

// commonBinaryDirs are the package-manager install locations, in the order
// the CLI checks them.
func commonBinaryDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	if runtime.GOOS == "windows" {
		return []string{
			filepath.Join(home, "scoop", "shims"),
			// The manifest name, old and new: `scoop install` picks one.
			filepath.Join(home, "scoop", "apps", "cinder-mcp", "current"),
			filepath.Join(home, "scoop", "apps", "repotory-mcp", "current"),
		}
	}
	return []string{
		"/opt/homebrew/bin",
		"/usr/local/bin",
		"/usr/local/opt/cinder-mcp/bin",
		"/usr/local/opt/repotory-mcp/bin",
	}
}
