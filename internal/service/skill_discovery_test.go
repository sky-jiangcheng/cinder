package service

import (
	"os"
	"path/filepath"
	"testing"
)

func writeLocalSkillPackage(t *testing.T, home, agentRel, name, body string) string {
	t.Helper()
	dir := filepath.Join(home, filepath.FromSlash(agentRel), name)
	if err := os.MkdirAll(filepath.Join(dir, "references"), 0750); err != nil {
		t.Fatal(err)
	}
	md := "---\nname: " + name + "\ndescription: " + name + " helper\nversion: \"0.1.0\"\n---\n\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(md), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "references", "guide.md"), []byte("guide body"), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestDiscoverLocalSkills(t *testing.T) {
	svc, _ := setupService(t)
	svc.skillsDir = t.TempDir()

	home := t.TempDir()
	writeLocalSkillPackage(t, home, ".claude/skills", "alpha-skill", "alpha")
	writeLocalSkillPackage(t, home, ".codex/skills", "repotory", "self") // excluded by name
	// A directory without SKILL.md must be skipped.
	if err := os.MkdirAll(filepath.Join(home, ".cursor/skills/no-manifest"), 0750); err != nil {
		t.Fatal(err)
	}

	prevHome := os.Getenv("HOME")
	os.Setenv("HOME", home)
	t.Cleanup(func() { os.Setenv("HOME", prevHome) })

	cands, err := svc.DiscoverLocalSkills()
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if len(cands) != 1 {
		t.Fatalf("expected 1 candidate, got %+v", cands)
	}
	c := cands[0]
	if c.Name != "alpha-skill" || c.Source != "claude" || c.Installed {
		t.Fatalf("unexpected candidate: %+v", c)
	}
	if c.SourcePath == "" || c.Description == "" {
		t.Fatalf("candidate missing provenance: %+v", c)
	}
}

func TestInstallLocalSkillCopiesAndRecordsProvenance(t *testing.T) {
	svc, _ := setupService(t)
	svc.skillsDir = t.TempDir()

	home := t.TempDir()
	src := writeLocalSkillPackage(t, home, ".claude/skills", "local-skill", "body")

	prevHome := os.Getenv("HOME")
	os.Setenv("HOME", home)
	t.Cleanup(func() { os.Setenv("HOME", prevHome) })

	rec, err := svc.InstallLocalSkill(src)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if rec.Name != "local-skill" || rec.Source != "claude" || rec.SourcePath != src {
		t.Fatalf("record provenance wrong: %+v", rec)
	}
	files, err := svc.SkillFiles("local-skill")
	if err != nil || len(files) != 2 {
		t.Fatalf("SkillFiles = %v, %v", files, err)
	}

	// A second install of the same name is refused rather than overwriting.
	if _, err := svc.InstallLocalSkill(src); err == nil {
		t.Fatal("expected duplicate install to be rejected")
	}
}

func TestInstallLocalSkillRejectsMissingPackage(t *testing.T) {
	svc, _ := setupService(t)
	svc.skillsDir = t.TempDir()
	if _, err := svc.InstallLocalSkill(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("expected error for missing source directory")
	}
}
