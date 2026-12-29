package service

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"repotory/internal/db"
)

func seedCleanupSkill(t *testing.T, svc *Service, name string, ageDays int) {
	t.Helper()
	zipPath := makeSkillZip(t, map[string]string{
		name + "/SKILL.md": "---\nname: " + name + "\ndescription: " + name + "\n---\n# " + name + "\n",
	})
	if _, err := svc.ImportSkillZip(zipPath); err != nil {
		t.Fatal(err)
	}
	if err := svc.ToggleSkill(name, false); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC().AddDate(0, 0, -ageDays).Format("2006-01-02 15:04:05")
	if _, err := svc.db.Exec(`UPDATE skills SET created_at = ? WHERE name = ?`, stamp, name); err != nil {
		t.Fatal(err)
	}
}

func TestSkillCleanupPolicyDefaultsAndValidation(t *testing.T) {
	svc, _ := setupService(t)
	p, err := svc.SkillCleanupPolicy()
	if err != nil || p.Enabled || p.IdleDays != 30 || !p.OnlyDisabled || p.IntervalHours != 24 {
		t.Fatalf("unexpected default policy: %+v %v", p, err)
	}
	if _, err := svc.SetSkillCleanupPolicy(`{"enabled":true,"idle_days":0}`); err == nil {
		t.Fatal("idle_days=0 must be rejected")
	}
	updated, err := svc.SetSkillCleanupPolicy(`{"enabled":true,"idle_days":45,"only_disabled":false,"interval_hours":12,"whitelist":["keep-me","keep-me"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Enabled || updated.IdleDays != 45 || updated.OnlyDisabled || updated.IntervalHours != 12 || len(updated.Whitelist) != 1 {
		t.Fatalf("unexpected saved policy: %+v", updated)
	}
	got, err := svc.SkillCleanupPolicy()
	if err != nil || !got.Enabled || got.Whitelist[0] != "keep-me" {
		t.Fatalf("policy did not persist: %+v %v", got, err)
	}
}

func TestSkillCleanupPreviewAndPolicyRunMovesToTrash(t *testing.T) {
	svc, _ := setupService(t)
	svc.skillsDir = t.TempDir()
	seedCleanupSkill(t, svc, "old-unused", 60)
	seedCleanupSkill(t, svc, "old-active", 60)
	seedCleanupSkill(t, svc, "fresh-unused", 3)
	seedCleanupSkill(t, svc, "keep-me", 90)
	if err := svc.ToggleSkill("old-active", true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetSkillCleanupPolicy(`{"enabled":true,"idle_days":30,"only_disabled":false,"interval_hours":24,"whitelist":["keep-me"]}`); err != nil {
		t.Fatal(err)
	}
	preview, err := svc.SkillCleanupPreview(nil)
	if err != nil || len(preview) != 2 {
		t.Fatalf("preview = %+v %v", preview, err)
	}
	res, err := svc.SkillCleanupRun(true, nil)
	if err != nil || len(res.Cleaned) != 2 {
		t.Fatalf("cleanup = %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(res.TrashDir, "old-unused", "SKILL.md")); err != nil {
		t.Fatalf("trashed package must keep its assets: %v", err)
	}
	remaining, err := svc.ListSkills(false)
	if err != nil || len(remaining) != 2 {
		t.Fatalf("remaining skills = %+v %v", remaining, err)
	}
	logRows, err := svc.ListSkillCleanupLog(10)
	if err != nil || len(logRows) != 2 || logRows[0].Action != "auto" {
		t.Fatalf("cleanup audit = %+v %v", logRows, err)
	}
}

func TestSkillCleanupOnlyDisabledAndLastUsed(t *testing.T) {
	svc, _ := setupService(t)
	svc.skillsDir = t.TempDir()
	seedCleanupSkill(t, svc, "idle-one", 60)
	seedCleanupSkill(t, svc, "active-one", 60)
	if err := svc.ToggleSkill("active-one", true); err != nil {
		t.Fatal(err)
	}
	preview, err := svc.SkillCleanupPreview(nil)
	if err != nil || len(preview) != 1 || preview[0].Name != "idle-one" {
		t.Fatalf("only-disabled preview = %+v %v", preview, err)
	}
	// Recording usage makes a skill fresh again, protecting it from cleanup.
	if err := db.TouchSkillUsed(svc.db, "idle-one"); err != nil {
		t.Fatal(err)
	}
	preview, err = svc.SkillCleanupPreview(nil)
	if err != nil || len(preview) != 0 {
		t.Fatalf("touched skill must not be idle: %+v %v", preview, err)
	}
}

func TestSkillBulkActionAndManualCleanup(t *testing.T) {
	svc, _ := setupService(t)
	svc.skillsDir = t.TempDir()
	seedCleanupSkill(t, svc, "bulk-a", 1)
	seedCleanupSkill(t, svc, "bulk-b", 1)
	if _, err := svc.SkillBulkAction("disable", []string{"bulk-a", "bulk-b"}); err != nil {
		t.Fatal(err)
	}
	disabled, err := svc.ListSkills(false)
	if err != nil || disabled[0].Enabled || disabled[1].Enabled {
		t.Fatalf("bulk disable failed: %+v %v", disabled, err)
	}
	if _, err := svc.SkillBulkAction("enable", []string{"bulk-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SkillBulkAction("unknown", []string{"bulk-a"}); err == nil {
		t.Fatal("unknown action must be rejected")
	}
	res, err := svc.SkillBulkAction("cleanup", []string{"bulk-a", "bulk-b"})
	if err != nil || len(res.Cleaned) != 2 {
		t.Fatalf("bulk cleanup = %+v %v", res, err)
	}
	remaining, err := svc.ListSkills(false)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("all skills should be cleaned: %+v %v", remaining, err)
	}
}
