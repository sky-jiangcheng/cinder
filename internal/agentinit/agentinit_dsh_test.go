package agentinit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dshFixtureHome builds a temp home holding one existing profile (with a
// user-edited patch file) and one bare profile (cordis.yml only, no patch
// layer yet), plus a fake plugin checkout.
func dshFixtureHome(t *testing.T) (home, pluginDir string) {
	t.Helper()
	home = t.TempDir()
	pluginDir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(pluginDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "src", "index.ts"), []byte("export const name='repotory'\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	desktop := filepath.Join(home, ".dsh", "profiles", "desktop")
	if err := os.MkdirAll(desktop, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(desktop, "cordis.yml"), []byte("[]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A user-edited patch layer: the registration must append, never rewrite.
	if err := os.WriteFile(filepath.Join(desktop, "cordis.patch.yml"), []byte(
		"# Your patch layer for this dsh profile, applied after every bundle layer:\n"+
			"# a top-level YAML array of loader patch entries.\n"+
			"- id: agent-default-model\n"+
			"  name: \"@deepseek-ai/dsh-agent-default-model\"\n"+
			"  config:\n"+
			"    provider: openrouter\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	work := filepath.Join(home, ".dsh", "profiles", "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "cordis.yml"), []byte("[]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return home, pluginDir
}

func registerDSHFixture(t *testing.T, home, pluginDir string) *Report {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "repotory-mcp")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REPOTORY_DSH_PLUGIN_DIR", pluginDir)
	report, err := Register(Options{
		TargetDir: t.TempDir(),
		BinPath:   bin,
		HomeDir:   home,
		Clients:   []Client{ClientDSH},
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	return report
}

// Registering DSH appends the repotory entry to every profile's patch layer
// — including profiles that had no patch file at all — and leaves every other
// entry byte-identical. A second run changes nothing.
func TestRegisterDSHPluginPatch(t *testing.T) {
	home, pluginDir := dshFixtureHome(t)
	report := registerDSHFixture(t, home, pluginDir)

	if len(report.Files) != 1 {
		t.Fatalf("expected 1 file result, got %d", len(report.Files))
	}
	if report.Files[0].Status != StatusUpdated {
		t.Fatalf("status = %s (%s), want updated", report.Files[0].Status, report.Files[0].Note)
	}

	desktop, err := os.ReadFile(filepath.Join(home, ".dsh", "profiles", "desktop", "cordis.patch.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(desktop)
	if !strings.Contains(text, "id: agent-default-model") || !strings.Contains(text, "provider: openrouter") {
		t.Fatal("the user's existing patch entries did not survive the merge:\n" + text)
	}
	if !strings.Contains(text, "id: repotory") || !strings.Contains(text, filepath.ToSlash(filepath.Join(pluginDir, "src", "index.ts"))) {
		t.Fatal("the repotory entry is missing:\n" + text)
	}
	// The backup convention applies here too.
	if _, err := os.Stat(filepath.Join(home, ".dsh", "profiles", "desktop", "cordis.patch.yml"+BackupSuffix)); err != nil {
		t.Fatal("no backup written before the merge")
	}

	// A profile without a patch file gets one with the native header.
	work, err := os.ReadFile(filepath.Join(home, ".dsh", "profiles", "work", "cordis.patch.yml"))
	if err != nil {
		t.Fatalf("work profile patch: %v", err)
	}
	if !strings.Contains(string(work), "applied after every bundle layer") || !strings.Contains(string(work), "id: repotory") {
		t.Fatalf("fresh patch file malformed:\n%s", work)
	}

	// Idempotent: a second register reports unchanged everywhere.
	again := registerDSHFixture(t, home, pluginDir)
	if again.Files[0].Status != StatusUnchanged {
		t.Fatalf("second register status = %s (%s), want unchanged", again.Files[0].Status, again.Files[0].Note)
	}
}

// An existing `id: repotory` entry the user pointed somewhere else is theirs:
// the registration reports unchanged instead of rewriting their path —
// including when no plugin directory is configured at all. Single-profile
// home: a second, unregistered profile would legitimately fail on the
// missing plugin dir, which is a different scenario.
func TestRegisterDSHRespectsUserPath(t *testing.T) {
	home, _ := dshFixtureHome(t)
	if err := os.RemoveAll(filepath.Join(home, ".dsh", "profiles", "work")); err != nil {
		t.Fatal(err)
	}
	patchPath := filepath.Join(home, ".dsh", "profiles", "desktop", "cordis.patch.yml")
	if err := os.WriteFile(patchPath, []byte(
		"- insert:\n  - id: repotory\n    name: '/elsewhere/my-plugin/src/index.ts'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pluginDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pluginDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "src", "index.ts"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	report := registerDSHFixture(t, home, pluginDir)

	if report.Files[0].Status != StatusUnchanged {
		t.Fatalf("status = %s (%s), want unchanged", report.Files[0].Status, report.Files[0].Note)
	}
	raw, _ := os.ReadFile(patchPath)
	if !strings.Contains(string(raw), "/elsewhere/my-plugin/src/index.ts") {
		t.Fatal("the user's hand-pointed entry was rewritten")
	}
}

// Unregistering removes exactly the registerDSH-shaped block — comments and
// all — and nothing else; a second pass is a no-op.
func TestUnregisterDSHPluginPatch(t *testing.T) {
	home, pluginDir := dshFixtureHome(t)
	registerDSHFixture(t, home, pluginDir)

	bin := filepath.Join(t.TempDir(), "repotory-mcp")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	report, err := Unregister(Options{TargetDir: t.TempDir(), Clients: []Client{ClientDSH}, HomeDir: home})
	if err != nil {
		t.Fatalf("Unregister: %v", err)
	}
	if report.Files[0].Status != StatusRemoved {
		t.Fatalf("status = %s (%s), want removed", report.Files[0].Status, report.Files[0].Note)
	}

	desktop, err := os.ReadFile(filepath.Join(home, ".dsh", "profiles", "desktop", "cordis.patch.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(desktop)
	if strings.Contains(text, "id: repotory") || strings.Contains(text, "Cinder 知识层插件") {
		t.Fatal("the repotory block survived the unregister:\n" + text)
	}
	if !strings.Contains(text, "id: agent-default-model") {
		t.Fatal("the user's own entries were collateral damage:\n" + text)
	}

	again, err := Unregister(Options{TargetDir: t.TempDir(), Clients: []Client{ClientDSH}, HomeDir: home})
	if err != nil {
		t.Fatalf("second Unregister: %v", err)
	}
	if again.Files[0].Status != StatusUnchanged {
		t.Fatalf("second unregister status = %s, want unchanged", again.Files[0].Status)
	}
}

// Without a plugin directory the registration fails with guidance, never with
// a guess; the patch files stay untouched.
func TestRegisterDSHRequiresPluginDir(t *testing.T) {
	home, _ := dshFixtureHome(t)
	bin := filepath.Join(t.TempDir(), "repotory-mcp")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REPOTORY_DSH_PLUGIN_DIR", "")
	report, err := Register(Options{
		TargetDir:    t.TempDir(),
		BinPath:      bin,
		HomeDir:      home,
		Clients:      []Client{ClientDSH},
		DSHPluginDir: "",
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if report.Files[0].Status != StatusFailed {
		t.Fatalf("status = %s (%s), want failed", report.Files[0].Status, report.Files[0].Note)
	}
	if !strings.Contains(report.Files[0].Note, "REPOTORY_DSH_PLUGIN_DIR") {
		t.Fatalf("note lacks guidance: %s", report.Files[0].Note)
	}
	if strings.Contains(report.Files[0].Note, "Options.DSHPluginDir") {
		t.Fatalf("note leaks an internal Go field name: %s", report.Files[0].Note)
	}
	patch, err := os.ReadFile(filepath.Join(home, ".dsh", "profiles", "desktop", "cordis.patch.yml"))
	if err != nil || strings.Contains(string(patch), "id: repotory") {
		t.Fatalf("patch file was touched on failure: %v", err)
	}
}

// Registration from a Cinder checkout (or one level below) finds the plugin
// without an env var, but only when src/index.ts is actually there.
func TestRegisterDSHDiscoversPluginFromWorkingDirectory(t *testing.T) {
	home, _ := dshFixtureHome(t)
	bin := filepath.Join(t.TempDir(), "repotory-mcp")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	pluginDir := filepath.Join(root, "dsh-plugin-repotory")
	if err := os.MkdirAll(filepath.Join(pluginDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "src", "index.ts"), []byte("export const name = 'repotory'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "web")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	t.Setenv("REPOTORY_DSH_PLUGIN_DIR", "")

	report, err := Register(Options{
		TargetDir: t.TempDir(),
		BinPath:   bin,
		HomeDir:   home,
		Clients:   []Client{ClientDSH},
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if report.Files[0].Status != StatusUpdated {
		t.Fatalf("status = %s (%s), want updated", report.Files[0].Status, report.Files[0].Note)
	}
	patch, err := os.ReadFile(filepath.Join(home, ".dsh", "profiles", "desktop", "cordis.patch.yml"))
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.ToSlash(filepath.Join(pluginDir, "src", "index.ts"))
	if !strings.Contains(string(patch), "name: '"+want+"'") {
		t.Fatalf("patch does not point at discovered plugin %s:\n%s", want, patch)
	}
}

// An explicit or env plugin path is authoritative: discovery must not paper
// over a misconfigured path with a nearby checkout.
func TestRegisterDSHExplicitPathWinsOverDiscovery(t *testing.T) {
	home, _ := dshFixtureHome(t)
	bin := filepath.Join(t.TempDir(), "repotory-mcp")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	pluginDir := filepath.Join(root, "dsh-plugin-repotory")
	if err := os.MkdirAll(filepath.Join(pluginDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "src", "index.ts"), []byte("\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	t.Setenv("REPOTORY_DSH_PLUGIN_DIR", "")
	bad := filepath.Join(t.TempDir(), "missing-plugin")

	report, err := Register(Options{
		TargetDir:    t.TempDir(),
		BinPath:      bin,
		HomeDir:      home,
		Clients:      []Client{ClientDSH},
		DSHPluginDir: bad,
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if report.Files[0].Status != StatusFailed || !strings.Contains(report.Files[0].Note, bad) {
		t.Fatalf("status = %s (%s), want failed mentioning the explicit path", report.Files[0].Status, report.Files[0].Note)
	}
}

// The macOS .app bundle is the distribution shape for installed users: their
// working directory is not a source checkout, so discovery has to look inside
// Contents/Resources relative to the bundled executable.
func TestResolveDSHPluginDirFromMacOSAppBundle(t *testing.T) {
	t.Setenv("REPOTORY_DSH_PLUGIN_DIR", "")
	app := filepath.Join(t.TempDir(), "Cinder.app")
	plugin := filepath.Join(app, "Contents", "Resources", "dsh-plugin-repotory")
	if err := os.MkdirAll(filepath.Join(plugin, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugin, "src", "index.ts"), []byte("\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(app, "Contents", "MacOS", "cinder")
	wd := t.TempDir()
	if got := resolveDSHPluginDirFrom("", exe, wd); got != plugin {
		t.Fatalf("resolved %q, want bundled %q", got, plugin)
	}
	// A directory without the plugin entry must not be claimed.
	if err := os.Remove(filepath.Join(plugin, "src", "index.ts")); err != nil {
		t.Fatal(err)
	}
	if got := resolveDSHPluginDirFrom("", exe, wd); got != "" {
		t.Fatalf("claimed an empty bundle: %q", got)
	}
}
