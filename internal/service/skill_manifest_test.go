package service

import "testing"

func TestParseSkillManifest_EmptyWhenNoCinderKey(t *testing.T) {
	md := "---\nname: demo\ndescription: d\n---\n# body\n"
	m, err := parseSkillManifest(md)
	if err != nil {
		t.Fatal(err)
	}
	if m.HasGate() {
		t.Fatal("expected no gate without a cinder key")
	}
	if len(m.ReportFiles()) != len(defaultSkillReportFiles) {
		t.Fatalf("expected default report files, got %v", m.ReportFiles())
	}
	if len(m.Stages()) != len(defaultSkillStages) {
		t.Fatalf("expected default stages, got %v", m.Stages())
	}
}

func TestParseSkillManifest_ReadsDeclaredProfile(t *testing.T) {
	cinder := `{"gate":{"entry_script":"scripts/branch_plan.py","inputs":[{"key":"project","label":"项目","type":"text","required":true}],"plan_fields":["status","repositories"]},"external":"git","progress":{"item_label":"仓库","stages":["pending","reviewed"]},"report":{"files":["index.html","findings.json"]}}`
	md := "---\nname: demo\ndescription: d\ncinder: '" + cinder + "'\n---\n# body\n"
	m, err := parseSkillManifest(md)
	if err != nil {
		t.Fatal(err)
	}
	if !m.HasGate() || m.EntryScript() != "scripts/branch_plan.py" {
		t.Fatalf("gate = %+v", m.Gate)
	}
	if m.External != "git" {
		t.Fatalf("external = %q", m.External)
	}
	if len(m.Gate.Inputs) != 1 || m.Gate.Inputs[0].Key != "project" {
		t.Fatalf("inputs = %+v", m.Gate.Inputs)
	}
	if len(m.Gate.PlanFields) != 2 {
		t.Fatalf("plan fields = %v", m.Gate.PlanFields)
	}
	if m.ItemLabel() != "仓库" {
		t.Fatalf("item label = %q", m.ItemLabel())
	}
	if len(m.Stages()) != 2 || m.Stages()[1] != "reviewed" {
		t.Fatalf("stages = %v", m.Stages())
	}
	if len(m.ReportFiles()) != 2 {
		t.Fatalf("report files = %v", m.ReportFiles())
	}
}

func TestParseSkillManifest_InvalidJSON(t *testing.T) {
	md := "---\nname: demo\ncinder: '{not json'\n---\n"
	if _, err := parseSkillManifest(md); err == nil {
		t.Fatal("expected invalid JSON error")
	}
}

func TestParseSkillManifest_NoFrontmatter(t *testing.T) {
	m, err := parseSkillManifest("# just body")
	if err != nil {
		t.Fatal(err)
	}
	if m.HasGate() {
		t.Fatal("expected empty manifest without frontmatter")
	}
}
