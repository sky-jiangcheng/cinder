package db

import (
	"path/filepath"
	"testing"
)

func TestSkillApprovalsMigrationTablesExist(t *testing.T) {
	dir := t.TempDir()
	database, err := InitDB(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer database.Close()

	for _, table := range []string{"skill_approvals", "skill_approval_items", "skill_external_audits"} {
		var n int
		if err := database.QueryRow(
			"SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("table %s should exist after migration", table)
		}
	}
}

func TestSkillApprovalCRUDAndDecisionOnce(t *testing.T) {
	database := setupTestDB(t)
	defer database.Close()

	id, err := InsertSkillApproval(database, SkillApprovalRecord{
		Skill: "demo-skill", Title: "demo", InputsJSON: `{"project":"demo"}`,
		PlanJSON: `{"status":"awaiting_user_confirmation","repositories":[]}`, PlanSHA256: "abc",
	})
	if err != nil {
		t.Fatalf("insert approval: %v", err)
	}
	rec, err := GetSkillApproval(database, id)
	if err != nil {
		t.Fatalf("get approval: %v", err)
	}
	if rec.Status != "pending" {
		t.Fatalf("status = %q, want pending", rec.Status)
	}

	if err := UpsertSkillApprovalItem(database, SkillApprovalItem{
		ApprovalID: id, ItemKey: "repo-a", Status: "pending", Detail: "awaiting", PayloadJSON: `{"branch":"main"}`,
	}); err != nil {
		t.Fatalf("upsert item: %v", err)
	}
	items, err := ListSkillApprovalItems(database, id)
	if err != nil {
		t.Fatalf("list items: %v", err)
	}
	if len(items) != 1 || items[0].ItemKey != "repo-a" {
		t.Fatalf("items = %+v", items)
	}

	if err := InsertSkillExternalAudit(database, SkillExternalAudit{
		ApprovalID: id, Provider: "git", ItemKey: "repo-a", Action: "fetch", Target: "main", Status: "ok",
	}); err != nil {
		t.Fatalf("insert audit: %v", err)
	}
	audits, err := ListSkillExternalAudits(database, id, 10)
	if err != nil {
		t.Fatalf("list audits: %v", err)
	}
	if len(audits) != 1 || audits[0].Action != "fetch" {
		t.Fatalf("audits = %+v", audits)
	}

	if err := DecideSkillApproval(database, id, "approved", `{"approved":true}`); err != nil {
		t.Fatalf("decide approved: %v", err)
	}
	// A decided card cannot be decided again.
	if err := DecideSkillApproval(database, id, "rejected", `{}`); err == nil {
		t.Fatal("second decision must fail")
	}

	latest, err := LatestApprovedSkillApproval(database, "demo-skill")
	if err != nil {
		t.Fatalf("latest approved: %v", err)
	}
	if latest.ID != id {
		t.Fatalf("latest approved id = %d, want %d", latest.ID, id)
	}
}
