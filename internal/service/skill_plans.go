package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"repotory/internal/db"
	"repotory/internal/platform"
)

const skillMaxReportBytes = 4 << 20 // 4 MiB per report input

// skillReportFiles is the exact write allowlist (SKILL.md §6). No other file
// can be produced for a skill review report.
var skillReportFiles = map[string]bool{
	"index.html": true, "findings.json": true,
	"coverage.csv": true, "manifest.json": true,
}

func skillReportAllowedFile(name string) bool { return skillReportFiles[name] }

var (
	secretKeyValuePattern = regexp.MustCompile(`(?i)\b(authorization|cookie|set-cookie|token|password|passwd|secret|api[_-]?key|access[_-]?key|client[_-]?secret|private[_-]?key)\b(\s*[:=]\s*["']?)([^\[\s"',;&<][^\s"',;&<]*)`)
	bearerPattern         = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{8,}`)
	pemBlockPattern       = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`)
	dbURLPasswordPattern  = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^:/\s]+:)[^\[@\s/][^@\s/]*(@)`)
	awsAccessKeyPattern   = regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)
)

// skillRedactSecrets removes credential values while keeping their location
// and type, so findings stay actionable without copying real secrets. Bearer
// tokens go first, and existing [REDACTED:...] markers are skipped so the
// function stays idempotent.
func skillRedactSecrets(text string) string {
	text = pemBlockPattern.ReplaceAllString(text, "[REDACTED:PRIVATE_KEY]")
	text = bearerPattern.ReplaceAllString(text, "Bearer [REDACTED:BEARER_TOKEN]")
	text = secretKeyValuePattern.ReplaceAllString(text, "${1}${2}[REDACTED:${1}]")
	text = dbURLPasswordPattern.ReplaceAllString(text, "${1}[REDACTED:DB_PASSWORD]${2}")
	text = awsAccessKeyPattern.ReplaceAllString(text, "[REDACTED:ACCESS_KEY_ID]")
	return text
}

func skillSHA256(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

func skillGetString(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

// SkillPreparePlan runs the package's read-only scripts/branch_plan.py and
// stores its verbatim JSON as a pending approval card (S2 #8). It never runs
// git commands, never fetches and never starts a source review.
func (s *Service) SkillPreparePlan(ctx context.Context, skill, workbook, workspace, project string) (db.SkillPlanRecord, error) {
	project = strings.TrimSpace(project)
	workbook = strings.TrimSpace(workbook)
	workspace = strings.TrimSpace(workspace)
	if project == "" || workbook == "" || workspace == "" {
		return db.SkillPlanRecord{}, fmt.Errorf("skill, workbook, workspace and project are required")
	}
	res, err := s.SkillRunScript(ctx, skill, "scripts/branch_plan.py", []string{
		"--workbook", workbook, "--workspace", workspace, "--project", project,
	}, "plan")
	if err != nil {
		return db.SkillPlanRecord{}, err
	}
	if res.ExitCode != 0 {
		return db.SkillPlanRecord{}, fmt.Errorf("branch_plan.py exited %d: %s", res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	if res.Truncated {
		return db.SkillPlanRecord{}, fmt.Errorf("branch plan output was truncated; narrow the project list")
	}
	var plan map[string]any
	if err := json.Unmarshal([]byte(res.Stdout), &plan); err != nil {
		return db.SkillPlanRecord{}, fmt.Errorf("parse branch plan JSON: %w", err)
	}
	if skillGetString(plan, "status") != "awaiting_user_confirmation" {
		return db.SkillPlanRecord{}, fmt.Errorf("branch plan is not in awaiting_user_confirmation state")
	}
	if net, ok := plan["network_accessed"].(bool); !ok || net {
		return db.SkillPlanRecord{}, fmt.Errorf("branch plan must not report network access")
	}
	if skillGetString(plan, "project") != project {
		return db.SkillPlanRecord{}, fmt.Errorf("branch plan project mismatch")
	}
	sha := skillGetString(plan, "workbook_sha256")
	if len(sha) != 64 {
		return db.SkillPlanRecord{}, fmt.Errorf("branch plan is missing a valid workbook_sha256")
	}
	wb := skillGetString(plan, "workbook")
	repos, ok := plan["repositories"].([]any)
	if !ok || len(repos) == 0 {
		return db.SkillPlanRecord{}, fmt.Errorf("branch plan has no repositories")
	}
	for _, raw := range repos {
		repo, ok := raw.(map[string]any)
		if !ok {
			return db.SkillPlanRecord{}, fmt.Errorf("branch plan has a malformed repository row")
		}
		for _, key := range []string{"repo", "local_path", "target_branch", "listed_actual_branch", "branch_difference", "branch_missing", "git_exists"} {
			if _, exists := repo[key]; !exists {
				return db.SkillPlanRecord{}, fmt.Errorf("branch plan repository row is missing %q", key)
			}
		}
	}
	canonical, err := json.Marshal(plan)
	if err != nil {
		return db.SkillPlanRecord{}, err
	}
	id, err := db.InsertSkillPlan(s.db, db.SkillPlanRecord{
		Skill: skill, Project: project, Workbook: wb, WorkbookSHA256: sha,
		PlanJSON: string(canonical),
	})
	if err != nil {
		return db.SkillPlanRecord{}, err
	}
	return db.GetSkillPlan(s.db, id)
}

// SkillListPlans returns recent approval cards, optionally scoped to one project.
func (s *Service) SkillListPlans(project string, limit int) ([]db.SkillPlanRecord, error) {
	return db.ListSkillPlans(s.db, strings.TrimSpace(project), limit)
}

// SkillConfirmPlan records a human decision on a pending card. Approving
// requires an explicit approved branch for every repository, a confirmation
// summary, a save mode and an explicit acknowledgement when the workbook's
// target/actual branches differ. Nothing is fetched or checked out here.
func (s *Service) SkillConfirmPlan(id int64, decision map[string]any) (db.SkillPlanRecord, error) {
	plan, err := db.GetSkillPlan(s.db, id)
	if err != nil {
		return db.SkillPlanRecord{}, err
	}
	if plan.Status != "pending" {
		return db.SkillPlanRecord{}, fmt.Errorf("skill plan %d is already %s", id, plan.Status)
	}
	if decision == nil {
		decision = map[string]any{}
	}
	approved, _ := decision["approved"].(bool)
	if !approved {
		stored, err := json.Marshal(map[string]any{
			"approved": false,
			"reason":   skillGetString(decision, "reason"),
		})
		if err != nil {
			return db.SkillPlanRecord{}, err
		}
		if err := db.DecideSkillPlan(s.db, id, "rejected", string(stored)); err != nil {
			return db.SkillPlanRecord{}, err
		}
		return db.GetSkillPlan(s.db, id)
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(plan.PlanJSON), &parsed); err != nil {
		return db.SkillPlanRecord{}, err
	}
	repos, _ := parsed["repositories"].([]any)
	branches, _ := decision["branches"].(map[string]any)
	if branches == nil {
		if raw, ok := decision["branches"].(map[string]string); ok {
			branches = map[string]any{}
			for k, v := range raw {
				branches[k] = v
			}
		}
	}
	if branches == nil {
		branches = map[string]any{}
	}
	needsAck := false
	approvedBranches := map[string]string{}
	for _, raw := range repos {
		repo, _ := raw.(map[string]any)
		name := skillGetString(repo, "repo")
		branch := strings.TrimSpace(fmt.Sprint(branches[name]))
		if branch == "" || branch == "<nil>" {
			return db.SkillPlanRecord{}, fmt.Errorf("approved_branch is required for %s", name)
		}
		if diff, _ := repo["branch_difference"].(bool); diff {
			needsAck = true
		}
		if missing, _ := repo["branch_missing"].(bool); missing {
			needsAck = true
		}
		approvedBranches[name] = branch
	}
	if needsAck {
		ack, _ := decision["ack_differences"].(bool)
		if !ack {
			return db.SkillPlanRecord{}, fmt.Errorf("target/actual branch differences must be explicitly acknowledged before approval")
		}
	}
	summary := skillGetString(decision, "summary")
	if summary == "" {
		return db.SkillPlanRecord{}, fmt.Errorf("confirmation summary is required")
	}
	saveMode := skillGetString(decision, "save_mode")
	if saveMode == "" {
		return db.SkillPlanRecord{}, fmt.Errorf("save mode is required")
	}
	pullLatest, _ := decision["pull_latest"].(bool)
	stored, err := json.Marshal(map[string]any{
		"approved":         true,
		"pull_latest":      pullLatest,
		"save_mode":        saveMode,
		"summary":          summary,
		"workspace_status": skillGetString(decision, "workspace_status"),
		"ack_differences":  needsAck,
		"branches":         approvedBranches,
	})
	if err != nil {
		return db.SkillPlanRecord{}, err
	}
	if err := db.DecideSkillPlan(s.db, id, "approved", string(stored)); err != nil {
		return db.SkillPlanRecord{}, err
	}
	return db.GetSkillPlan(s.db, id)
}

// SkillReportResult is the bounded result of writing one timestamped report
// directory. The directory path is the only report link the UI needs.
type SkillReportResult struct {
	Dir      string   `json:"dir"`
	Files    []string `json:"files"`
	Manifest string   `json:"manifest"`
}

// SkillWriteReport generates the four whitelisted report files from one
// findings source (S2 #9-#10). HTML is rendered from the same redacted
// findings JSON served to machines; manifest.json is assembled from the
// approved plan, never hand-written by the model.
func (s *Service) SkillWriteReport(planID int64, findingsJSON, coverageCSV, repoFactsJSON string) (SkillReportResult, error) {
	plan, err := db.GetSkillPlan(s.db, planID)
	if err != nil {
		return SkillReportResult{}, err
	}
	if plan.Status != "approved" {
		return SkillReportResult{}, fmt.Errorf("skill plan %d is not approved; confirm the plan before writing a report", planID)
	}
	if len(findingsJSON) > skillMaxReportBytes || len(coverageCSV) > skillMaxReportBytes || len(repoFactsJSON) > skillMaxReportBytes {
		return SkillReportResult{}, fmt.Errorf("report input exceeds %d MiB", skillMaxReportBytes>>20)
	}
	var findings map[string]any
	if err := json.Unmarshal([]byte(findingsJSON), &findings); err != nil {
		return SkillReportResult{}, fmt.Errorf("findings must be one JSON object: %w", err)
	}
	if _, ok := findings["findings"].([]any); !ok {
		return SkillReportResult{}, fmt.Errorf("findings JSON must contain a findings array")
	}
	repoFacts := map[string]any{}
	if strings.TrimSpace(repoFactsJSON) != "" {
		if err := json.Unmarshal([]byte(repoFactsJSON), &repoFacts); err != nil {
			return SkillReportResult{}, fmt.Errorf("repo facts must be a JSON object: %w", err)
		}
	}
	cleanFindings, err := json.MarshalIndent(findings, "", "  ")
	if err != nil {
		return SkillReportResult{}, err
	}
	findingsText := skillRedactSecrets(string(cleanFindings)) + "\n"
	// S3 #12: once any repository progress has been recorded, coverage.csv is
	// derived solely from those rows — never from a second, competing input.
	progress, err := s.SkillListProgress(planID)
	if err != nil {
		return SkillReportResult{}, err
	}
	stored, err := db.ListSkillRepoProgress(s.db, planID)
	if err != nil {
		return SkillReportResult{}, err
	}
	coverageText := ""
	if len(stored) > 0 {
		coverageText, err = s.skillCoverageCSV(planID, progress)
		if err != nil {
			return SkillReportResult{}, err
		}
	} else if strings.TrimSpace(coverageCSV) != "" {
		coverageText = skillRedactSecrets(coverageCSV)
		if !strings.HasSuffix(coverageText, "\n") {
			coverageText += "\n"
		}
	}

	var planData, decision map[string]any
	if err := json.Unmarshal([]byte(plan.PlanJSON), &planData); err != nil {
		return SkillReportResult{}, err
	}
	if err := json.Unmarshal([]byte(plan.DecisionJSON), &decision); err != nil {
		return SkillReportResult{}, err
	}
	branches, _ := decision["branches"].(map[string]any)
	repos, _ := planData["repositories"].([]any)
	mergedRepos := []map[string]any{}
	factsComplete := true
	for _, raw := range repos {
		repo, _ := raw.(map[string]any)
		name := skillGetString(repo, "repo")
		entry := map[string]any{}
		for _, key := range []string{"repo", "local_path", "target_branch", "listed_actual_branch", "branch_difference", "branch_missing", "git_exists"} {
			entry[key] = repo[key]
		}
		entry["approved_branch"] = branches[name]
		for _, key := range []string{"origin_url", "commit_sha", "commit_time", "pull_result", "workspace_status", "patch_sha256", "review_path"} {
			fact, ok := repoFacts[name].(map[string]any)
			var val string
			if ok {
				val = skillGetString(fact, key)
			}
			if val == "" {
				val = "unknown"
				factsComplete = false
			}
			entry[key] = val
		}
		mergedRepos = append(mergedRepos, entry)
	}
	// Render HTML from the exact redacted findings object written to
	// findings.json — one source of truth for machines and humans.
	var redactedFindings map[string]any
	if err := json.Unmarshal([]byte(findingsText), &redactedFindings); err != nil {
		return SkillReportResult{}, err
	}
	htmlText := skillRenderFindingsHTML(plan, decision, redactedFindings, mergedRepos, progress)
	manifest := map[string]any{
		"generated_at":        time.Now().UTC().Format(time.RFC3339),
		"skill":               plan.Skill,
		"skill_plan_id":       plan.ID,
		"workbook":            map[string]any{"path": plan.Workbook, "sha256": plan.WorkbookSHA256},
		"branch_plan_sha256":  skillSHA256(plan.PlanJSON),
		"sheet":               planData["sheet"],
		"project":             plan.Project,
		"network_accessed":    planData["network_accessed"],
		"confirmation":        decision,
		"repositories":        mergedRepos,
		"repo_facts_complete": factsComplete,
		"report": map[string]any{
			"files":             []string{"index.html", "findings.json", "coverage.csv", "manifest.json"},
			"findings_sha256":   skillSHA256(findingsText),
			"coverage_sha256":   skillSHA256(coverageText),
			"redaction_applied": true,
		},
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return SkillReportResult{}, err
	}
	contents := map[string]string{
		"index.html":    htmlText,
		"findings.json": findingsText,
		"coverage.csv":  coverageText,
		"manifest.json": string(manifestBytes) + "\n",
	}

	dir, err := s.newSkillReportDir(plan.Project)
	if err != nil {
		return SkillReportResult{}, err
	}
	files := []string{"index.html", "findings.json", "coverage.csv", "manifest.json"}
	sort.Strings(files)
	for _, name := range files {
		if !skillReportAllowedFile(name) {
			return SkillReportResult{}, fmt.Errorf("report file %q is not in the allowlist", name)
		}
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0640)
		if err != nil {
			return SkillReportResult{}, fmt.Errorf("write report %s: %w", name, err)
		}
		_, writeErr := f.WriteString(contents[name])
		closeErr := f.Close()
		if writeErr != nil {
			return SkillReportResult{}, writeErr
		}
		if closeErr != nil {
			return SkillReportResult{}, closeErr
		}
	}
	_ = db.SetSkillPlanReportDir(s.db, plan.ID, dir)
	return SkillReportResult{Dir: dir, Files: files, Manifest: filepath.Join(dir, "manifest.json")}, nil
}

// newSkillReportDir creates a fresh timestamped directory under <dataDir>/
// skill-reports/<project>/; O_EXCL on mkdir guarantees history is never overwritten.
func (s *Service) newSkillReportDir(project string) (string, error) {
	root := s.reportsDir
	if root == "" {
		root = platform.GetReportsDir()
	}
	safeProject := "default"
	if project != "" {
		clean := strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
				return r
			}
			return '-'
		}, project)
		if clean != "" {
			safeProject = clean
		}
	}
	base := filepath.Join(root, safeProject)
	if err := os.MkdirAll(base, 0750); err != nil {
		return "", err
	}
	now := time.Now()
	for i := 0; i < 100; i++ {
		name := fmt.Sprintf("%s-%d", now.Add(time.Duration(i)*time.Second).Format("20060102-150405"), i)
		dir := filepath.Join(base, name)
		if err := os.Mkdir(dir, 0750); err == nil {
			return dir, nil
		} else if !os.IsExist(err) {
			return "", err
		}
	}
	return "", fmt.Errorf("could not allocate a fresh report directory")
}

// skillRenderFindingsHTML renders the HTML view from the same findings object
// written to findings.json. All dynamic values are HTML-escaped.
func skillRenderFindingsHTML(plan db.SkillPlanRecord, decision map[string]any, findings map[string]any, repos []map[string]any, progress []db.SkillRepoProgress) string {
	var b strings.Builder
	b.WriteString("<!doctype html><html lang=\"zh\"><meta charset=\"utf-8\">")
	fmt.Fprintf(&b, "<title>Skill review · %s</title>", html.EscapeString(plan.Project))
	b.WriteString("<style>body{font-family:system-ui,sans-serif;margin:24px;color:var(--text,#222)}table{border-collapse:collapse;width:100%%}td,th{border:1px solid #ddd;padding:6px;text-align:left;vertical-align:top}code{font-family:ui-monospace,monospace}</style>")
	fmt.Fprintf(&b, "<h1>Skill review · %s</h1>", html.EscapeString(plan.Project))
	fmt.Fprintf(&b, "<p>Plan #%d · workbook <code>%s</code> · SHA256 <code>%s</code> · confirmed: %s</p>",
		plan.ID, html.EscapeString(plan.Workbook), html.EscapeString(plan.WorkbookSHA256), html.EscapeString(skillGetString(decision, "summary")))
	b.WriteString("<h2>Repositories</h2><table><tr><th>Repo</th><th>Target</th><th>Listed actual</th><th>Approved</th><th>Commit</th><th>Status</th></tr>")
	for _, r := range repos {
		fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>",
			html.EscapeString(fmt.Sprint(r["repo"])), html.EscapeString(fmt.Sprint(r["target_branch"])),
			html.EscapeString(fmt.Sprint(r["listed_actual_branch"])), html.EscapeString(fmt.Sprint(r["approved_branch"])),
			html.EscapeString(fmt.Sprint(r["commit_sha"])), html.EscapeString(fmt.Sprint(r["pull_result"])))
	}
	b.WriteString("</table><h2>Coverage</h2><table><tr><th>Repo</th><th>Review status</th><th>Update status</th><th>Commit</th><th>Note</th></tr>")
	for _, p := range progress {
		fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>",
			html.EscapeString(p.Repo), html.EscapeString(p.ReviewStatus),
			html.EscapeString(p.UpdateStatus), html.EscapeString(p.CommitSHA), html.EscapeString(p.Note))
	}
	b.WriteString("</table><h2>Findings</h2>")
	items, _ := findings["findings"].([]any)
	if len(items) == 0 {
		b.WriteString("<p>在已说明范围与方法下未发现可确认问题。</p>")
	} else {
		b.WriteString("<table><tr><th>Severity</th><th>Title</th><th>Location</th><th>Evidence</th><th>Impact</th><th>Fix</th></tr>")
		for _, raw := range items {
			item, _ := raw.(map[string]any)
			fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>",
				html.EscapeString(skillGetString(item, "severity")), html.EscapeString(skillGetString(item, "title")),
				html.EscapeString(skillGetString(item, "location")), html.EscapeString(fmt.Sprint(item["evidence"])),
				html.EscapeString(skillGetString(item, "impact")), html.EscapeString(skillGetString(item, "fix")))
		}
		b.WriteString("</table>")
	}
	b.WriteString("<p>Machine detail: <code>findings.json</code> · coverage: <code>coverage.csv</code> · provenance: <code>manifest.json</code></p></html>")
	return b.String()
}

// hasApprovedSkillPlan enforces "cross-round reviews re-confirm": only the
// latest plan card counts. A new pending card re-locks every other script.
func (s *Service) hasApprovedSkillPlan(name string) (bool, error) {
	plans, err := db.ListSkillPlans(s.db, "", 100)
	if err != nil {
		return false, err
	}
	for _, p := range plans {
		if p.Skill == name {
			return p.Status == "approved", nil
		}
	}
	return false, nil
}

// skillHasBranchPlan reports whether a package carries the branch-plan gate
// script. Only those packages require a confirmed plan before further scripts.
func (s *Service) skillHasBranchPlan(name string) bool {
	files, err := s.SkillFiles(name)
	if err != nil {
		return false
	}
	for _, f := range files {
		if f == "scripts/branch_plan.py" {
			return true
		}
	}
	return false
}
