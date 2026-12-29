package service

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// minimalPlanXLSX writes a single-sheet workbook matching scripts/branch_plan.py's
// four required headers, with one differing target/actual branch row.
func minimalPlanXLSX(t *testing.T, target, actual string) string {
	t.Helper()
	cells := []string{"项目", "仓库路径", "目标分支", "实际分支", "pay", `pay\pay-cbipay-third-api`, target, actual}
	var ss strings.Builder
	for _, v := range cells {
		ss.WriteString("<si><t>" + v + "</t></si>")
	}
	row := func(offset, rowNum int) string {
		var b strings.Builder
		b.WriteString(`<row r="` + string(rune('0'+rowNum)) + `">`)
		for i, col := range []string{"A", "B", "C", "D"} {
			b.WriteString(`<c r="` + col + string(rune('0'+rowNum)) + `" t="s"><v>` + string(rune('0'+offset+i)) + `</v></c>`)
		}
		b.WriteString(`</row>`)
		return b.String()
	}
	var buf strings.Builder
	buf.WriteString(`<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/sharedStrings.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sharedStrings+xml"/></Types>`)
	files := map[string]string{
		"[Content_Types].xml":        buf.String(),
		"_rels/.rels":                `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml":            `<?xml version="1.0"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="分支清单" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/sharedStrings" Target="sharedStrings.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<?xml version="1.0"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="8" uniqueCount="8">` + ss.String() + `</sst>`,
		"xl/worksheets/sheet1.xml":   `<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` + row(0, 1) + row(4, 2) + `</sheetData></worksheet>`,
	}
	p := filepath.Join(t.TempDir(), "plan.xlsx")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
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
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

// testPlanManifestCinder declares the approval gate for the test package,
// mirroring the real codex-security-review manifest (ADR-0099).
const testPlanManifestCinder = `{"gate":{"entry_script":"scripts/branch_plan.py","inputs":[{"key":"workbook","type":"file","required":true},{"key":"workspace","type":"dir","required":true},{"key":"project","type":"text","required":true}],"plan_fields":["status","network_accessed","repositories"]}}`

// stubBranchPlanScript mirrors scripts/branch_plan.py's output contract so
// service-level gate tests do not depend on the user's downloaded skill zip.
const stubBranchPlanScript = `import argparse, hashlib, json
from pathlib import Path
p = argparse.ArgumentParser()
p.add_argument('--workbook', required=True)
p.add_argument('--workspace', required=True)
p.add_argument('--project', required=True)
a = p.parse_args()
raw = Path(a.workbook).read_bytes()
local = (Path(a.workspace).resolve() / a.project / 'pay-cbipay-third-api')
print(json.dumps({
  'workbook': str(Path(a.workbook).resolve()),
  'workbook_sha256': hashlib.sha256(raw).hexdigest(),
  'sheet': '分支清单', 'project': a.project,
  'status': 'awaiting_user_confirmation', 'network_accessed': False,
  'repositories': [{'row': 2, 'repo': a.project + r'\pay-cbipay-third-api',
    'local_path': str(local), 'target_branch': 'feature-cbipay-3.0.6-customer-20260910',
    'listed_actual_branch': 'master', 'branch_difference': True,
    'branch_missing': False, 'approved_branch': None,
    'approval_status': 'pending', 'git_exists': (local / '.git').exists()}]
}, ensure_ascii=False))
`

func setupPlanSkill(t *testing.T) (*Service, string) {
	t.Helper()
	svc, _ := setupService(t)
	svc.skillsDir = t.TempDir()
	svc.reportsDir = t.TempDir()
	zipPath := makeSkillZip(t, map[string]string{
		"codex-security-review/SKILL.md": "---\nname: codex-security-review\ndescription: review\ncinder: '" + testPlanManifestCinder + "'\n---\n# Review\n",
		"codex-security-review/scripts/branch_plan.py": stubBranchPlanScript,
		"codex-security-review/scripts/other.py":       "print('other')\n",
	})
	if _, err := svc.ImportSkillZip(zipPath); err != nil {
		t.Fatal(err)
	}
	if err := svc.ToggleSkillScripts("codex-security-review", true); err != nil {
		t.Fatal(err)
	}
	return svc, filepath.Join(t.TempDir(), "workspace")
}

func TestSkillPlanApprovalGateAndReport(t *testing.T) {
	svc, workspace := setupPlanSkill(t)
	workbook := minimalPlanXLSX(t, "feature-cbipay-3.0.6-customer-20260910", "master")

	// Before approval, only the read-only branch planner may run.
	if _, err := svc.SkillRunScript(context.Background(), "codex-security-review", "scripts/other.py", nil, "test"); err == nil {
		t.Fatal("other.py must be blocked before plan confirmation")
	}
	plan, err := svc.PrepareSkillApproval(context.Background(), "codex-security-review", map[string]string{
		"workbook": workbook, "workspace": workspace, "project": "pay",
	})
	if err != nil {
		t.Fatalf("PrepareSkillApproval: %v", err)
	}
	if plan.Status != "pending" || len(plan.PlanSHA256) != 64 {
		t.Fatalf("unexpected pending card: %+v", plan)
	}
	if _, err := svc.SkillRunScript(context.Background(), "codex-security-review", "scripts/other.py", nil, "test"); err == nil {
		t.Fatal("other.py must stay blocked while a plan is pending")
	}
	if _, err := svc.SkillWriteReport(plan.ID, `{"findings":[]}`, "", ""); err == nil {
		t.Fatal("report must be refused before plan approval")
	}

	branch := "feature-cbipay-3.0.6-customer-20260910"
	baseDecision := map[string]any{
		"approved":    true,
		"pull_latest": true,
		"save_mode":   "independent snapshot",
		"summary":     "确认按清单分支拉取后审查",
		"ack_differences": true,
		"branches":    map[string]any{`pay\pay-cbipay-third-api`: branch},
	}
	approved, err := svc.ConfirmSkillApproval(plan.ID, baseDecision)
	if err != nil {
		t.Fatalf("ConfirmSkillApproval: %v", err)
	}
	if approved.Status != "approved" {
		t.Fatalf("status = %s", approved.Status)
	}
	if _, err := svc.ConfirmSkillApproval(plan.ID, baseDecision); err == nil {
		t.Fatal("a decided card must not be decided twice")
	}
	if _, err := svc.SkillRunScript(context.Background(), "codex-security-review", "scripts/other.py", nil, "test"); err != nil {
		t.Fatalf("other.py should be unlocked after approval: %v", err)
	}

	// A new pending card re-locks the package (cross-round re-confirmation).
	next, err := svc.PrepareSkillApproval(context.Background(), "codex-security-review", map[string]string{
		"workbook": workbook, "workspace": workspace, "project": "pay",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SkillRunScript(context.Background(), "codex-security-review", "scripts/other.py", nil, "test"); err == nil {
		t.Fatal("new pending card must re-lock other scripts")
	}
	if _, err := svc.ConfirmSkillApproval(next.ID, map[string]any{"approved": false, "reason": "暂不更新"}); err != nil {
		t.Fatal(err)
	}

	// Write a report from the first approved card and check every contract.
	findings := `{"findings":[{"severity":"high","title":"Auth bypass","location":"Api.java:42","evidence":"Bearer abcdefgh12345678 token=supersecret","impact":"越权","fix":"校验身份"}]}`
	res, err := svc.SkillWriteReport(approved.ID, findings, "repo,state\npay,checked\n", "")
	if err != nil {
		t.Fatalf("SkillWriteReport: %v", err)
	}
	wantFiles := []string{"coverage.csv", "findings.json", "index.html", "manifest.json"}
	if strings.Join(res.Files, ",") != strings.Join(wantFiles, ",") {
		t.Fatalf("files = %v", res.Files)
	}
	body, err := os.ReadFile(filepath.Join(res.Dir, "findings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "supersecret") || strings.Contains(string(body), "abcdefgh12345678") {
		t.Fatal("secrets leaked into findings.json")
	}
	if !strings.Contains(string(body), "[REDACTED:token]") {
		t.Fatal("redaction should preserve credential location/type")
	}
	htmlBody, err := os.ReadFile(filepath.Join(res.Dir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(htmlBody), "Auth bypass") || !strings.Contains(string(htmlBody), "[REDACTED:BEARER_TOKEN]") {
		t.Fatal("HTML must be rendered from the same redacted findings data")
	}
	manifestBody, err := os.ReadFile(res.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(manifestBody, &manifest); err != nil {
		t.Fatal(err)
	}
	approvalID, _ := manifest["approval_id"].(float64)
	if int64(approvalID) != approved.ID {
		t.Fatalf("manifest approval_id = %v, want %d", approvalID, approved.ID)
	}
	snapshot, _ := manifest["plan_snapshot"].(map[string]any)
	if snapshot == nil {
		t.Fatal("manifest must carry the plan snapshot")
	}
	if _, ok := snapshot["repositories"]; !ok {
		t.Fatal("plan snapshot should retain the gate output verbatim")
	}
	if len(skillGetString(manifest, "plan_sha256")) != 64 {
		t.Fatal("manifest plan_sha256 missing")
	}
	// Second write creates a distinct directory; history is never overwritten.
	res2, err := svc.SkillWriteReport(approved.ID, findings, "", "")
	if err != nil || res2.Dir == res.Dir {
		t.Fatalf("second report must use a fresh directory: %+v %v", res2, err)
	}
}

func TestSkillRedactSecretsAndReportAllowlist(t *testing.T) {
	in := "password: MyP@ss123\nAuthorization: Bearer abcdefgh12345678\n-----BEGIN RSA PRIVATE KEY-----\nabc\n-----END RSA PRIVATE KEY-----\npostgres://u:s3cr3t@host/db\nAKIAIOSFODNN7EXAMPLE"
	out := skillRedactSecrets(in)
	for _, forbidden := range []string{"MyP@ss123", "abcdefgh12345678", "s3cr3t", "AKIAIOSFODNN7EXAMPLE", "BEGIN RSA PRIVATE KEY"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("secret %q survived redaction: %s", forbidden, out)
		}
	}
	for _, want := range []string{"[REDACTED:password]", "[REDACTED:BEARER_TOKEN]", "[REDACTED:PRIVATE_KEY]", "[REDACTED:DB_PASSWORD]", "[REDACTED:ACCESS_KEY_ID]"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing redaction marker %q in %s", want, out)
		}
	}
	if !skillReportAllowedFile("index.html") || !skillReportAllowedFile("manifest.json") {
		t.Fatal("report allowlist must accept the four contract files")
	}
	if skillReportAllowedFile("../../evil.py") {
		t.Fatal("path traversal must not be allowed")
	}
}
