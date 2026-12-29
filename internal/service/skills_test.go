package service

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeSkillZip(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "skill.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

const sampleSkillMD = `---
name: demo-skill
description: A demo skill for testing
version: "1.0.0"
---

# Demo

Read [the guide](references/guide.md) before running scripts/plan.py.
`

func sampleSkillFiles() map[string]string {
	return map[string]string{
		"demo-skill/SKILL.md":            sampleSkillMD,
		"demo-skill/references/guide.md": "guide body",
		"demo-skill/scripts/plan.py":     "print('ok')\n",
	}
}

func TestImportSkillZipRoundTripAndUpgrade(t *testing.T) {
	svc, _ := setupService(t)
	svc.skillsDir = t.TempDir()

	rec, err := svc.ImportSkillZip(makeSkillZip(t, sampleSkillFiles()))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if rec.Name != "demo-skill" || rec.Description != "A demo skill for testing" || rec.Version != "1.0.0" || len(rec.SHA256) != 64 || !rec.Enabled {
		t.Fatalf("unexpected record: %+v", rec)
	}
	files, err := svc.SkillFiles("demo-skill")
	if err != nil || len(files) != 3 {
		t.Fatalf("SkillFiles = %v, %v", files, err)
	}
	body, err := svc.SkillReadFile("demo-skill", "references/guide.md")
	if err != nil || body != "guide body" {
		t.Fatalf("SkillReadFile = %q, %v", body, err)
	}

	if err := svc.ToggleSkill("demo-skill", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SkillReadFile("demo-skill", "SKILL.md"); err == nil {
		t.Fatal("disabled skill must not be readable")
	}

	// Re-import upgrades files and hashes but keeps the disabled state.
	upgraded := sampleSkillFiles()
	upgraded["demo-skill/SKILL.md"] = strings.Replace(sampleSkillMD, "A demo skill for testing", "Updated description", 1)
	rec2, err := svc.ImportSkillZip(makeSkillZip(t, upgraded))
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if rec2.Enabled || rec2.Description != "Updated description" || rec2.SHA256 == rec.SHA256 {
		t.Fatalf("upgrade changed enabled/hash unexpectedly: %+v", rec2)
	}
	if err := svc.ToggleSkill("demo-skill", true); err != nil {
		t.Fatal(err)
	}
	body, err = svc.SkillReadFile("demo-skill", "SKILL.md")
	if err != nil || !strings.Contains(body, "Updated description") {
		t.Fatalf("upgrade did not replace SKILL.md: %q, %v", body, err)
	}

	if err := svc.UninstallSkill("demo-skill"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ListSkills(false); err != nil {
		t.Fatal(err)
	}
	skills, _ := svc.ListSkills(false)
	if len(skills) != 0 {
		t.Fatalf("expected 0 skills after uninstall, got %d", len(skills))
	}
}

func TestImportSkillZipRejectsUnsafeEntries(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"zip-slip", map[string]string{"demo-skill/SKILL.md": sampleSkillMD, "../evil.md": "x"}, "unsafe zip entry path"},
		{"absolute", map[string]string{"/etc/passwd": "x"}, "unsafe zip entry path"},
		{"bad-extension", map[string]string{"demo-skill/SKILL.md": sampleSkillMD, "demo-skill/run.sh": "rm -rf /"}, "disallowed file extension"},
		{"multiple-top-dirs", map[string]string{"demo-skill/SKILL.md": sampleSkillMD, "other/a.md": "x"}, "multiple top-level directories"},
		{"name-mismatch", map[string]string{"demo-skill/SKILL.md": strings.Replace(sampleSkillMD, "name: demo-skill", "name: other-skill", 1)}, "does not match top-level directory"},
		{"no-skill-md", map[string]string{"demo-skill/readme.md": "x"}, "missing demo-skill/SKILL.md"},
		{"no-frontmatter", map[string]string{"demo-skill/SKILL.md": "# just markdown"}, "missing YAML frontmatter"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, _ := setupService(t)
			svc.skillsDir = t.TempDir()
			_, err := svc.ImportSkillZip(makeSkillZip(t, c.files))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("ImportSkillZip error = %v, want substring %q", err, c.want)
			}
		})
	}
}

func TestSkillReadFileConfinesToPackage(t *testing.T) {
	svc, _ := setupService(t)
	root := t.TempDir()
	svc.skillsDir = root
	if err := os.MkdirAll(filepath.Join(root, "other"), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "other", "secret.md"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ImportSkillZip(makeSkillZip(t, sampleSkillFiles())); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../other/secret.md", "/etc/passwd", "..", ""} {
		if _, err := svc.SkillReadFile("demo-skill", p); err == nil {
			t.Errorf("SkillReadFile(%q) should have been rejected", p)
		}
	}
	if _, err := svc.SkillFiles("../other"); err == nil {
		t.Error("SkillFiles should reject path traversal in name")
	}
}

func TestSkillPromptInjectionIsProgressive(t *testing.T) {
	svc, _ := setupService(t)
	svc.skillsDir = t.TempDir()
	if _, err := svc.ImportSkillZip(makeSkillZip(t, sampleSkillFiles())); err != nil {
		t.Fatal(err)
	}

	plain := svc.evidenceMessagesWithPrefetch(context.Background(), 0, "q", "", nil, "", "")
	if !strings.Contains(plain[0].Content, "demo-skill: A demo skill for testing") {
		t.Fatal("catalog name+description should always be present")
	}
	if strings.Contains(plain[0].Content, "Read [the guide]") {
		t.Fatal("SKILL.md body must not be injected without selection")
	}

	selected := svc.evidenceMessagesWithPrefetch(context.Background(), 0, "q", "", nil, "", "demo-skill")
	if !strings.Contains(selected[0].Content, "Selected skill: demo-skill") {
		t.Fatal("selected skill body missing")
	}
	if !strings.Contains(selected[0].Content, "the guide (package path: references/guide.md, read with skill_read_file)") {
		t.Fatalf("relative link was not rewritten for package tool: %s", selected[0].Content)
	}
}

func TestSkillToolsRegisteredInternally(t *testing.T) {
	svc, _ := setupService(t)
	defs := svc.toolRegistry.Definitions()
	names := map[string]bool{}
	for _, d := range defs {
		names[d.Function.Name] = true
	}
	for _, want := range []string{"skill_list_files", "skill_read_file"} {
		if !names[want] {
			t.Errorf("missing service-internal tool %q", want)
		}
	}
}
