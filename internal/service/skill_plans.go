package service

import (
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
// can be produced for a skill review report. The allowlist may be narrowed by
// the manifest's report.files declaration.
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

// SkillReportResult is the bounded result of writing one timestamped report
// directory. The directory path is the only report link the UI needs.
type SkillReportResult struct {
	Dir      string   `json:"dir"`
	Files    []string `json:"files"`
	Manifest string   `json:"manifest"`
}

// SkillWriteReport generates the whitelisted report files from one approved
// card (S2 #9-#10). HTML is rendered from the same redacted findings JSON
// served to machines; manifest.json is assembled from the approved card, never
// hand-written by the model. The report carries generic approval data; any
// sample facts the plan/decision contain stay inside their JSON snapshots.
func (s *Service) SkillWriteReport(planID int64, findingsJSON, coverageCSV, itemFactsJSON string) (SkillReportResult, error) {
	plan, err := db.GetSkillApproval(s.db, planID)
	if err != nil {
		return SkillReportResult{}, err
	}
	if plan.Status != "approved" {
		return SkillReportResult{}, fmt.Errorf("approval card %d is not approved; confirm the card before writing a report", planID)
	}
	if len(findingsJSON) > skillMaxReportBytes || len(coverageCSV) > skillMaxReportBytes || len(itemFactsJSON) > skillMaxReportBytes {
		return SkillReportResult{}, fmt.Errorf("report input exceeds %d MiB", skillMaxReportBytes>>20)
	}
	var findings map[string]any
	if err := json.Unmarshal([]byte(findingsJSON), &findings); err != nil {
		return SkillReportResult{}, fmt.Errorf("findings must be one JSON object: %w", err)
	}
	if _, ok := findings["findings"].([]any); !ok {
		return SkillReportResult{}, fmt.Errorf("findings JSON must contain a findings array")
	}
	itemFacts := map[string]any{}
	if strings.TrimSpace(itemFactsJSON) != "" {
		if err := json.Unmarshal([]byte(itemFactsJSON), &itemFacts); err != nil {
			return SkillReportResult{}, fmt.Errorf("item facts must be a JSON object: %w", err)
		}
	}
	cleanFindings, err := json.MarshalIndent(findings, "", "  ")
	if err != nil {
		return SkillReportResult{}, err
	}
	findingsText := skillRedactSecrets(string(cleanFindings)) + "\n"
	// Coverage.csv is derived solely from persisted progress rows once any have
	// been recorded — never from a second, competing model input.
	progress, err := s.SkillListApprovalItems(planID)
	if err != nil {
		return SkillReportResult{}, err
	}
	coverageText := ""
	if len(progress) > 0 {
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

	// Render HTML from the exact redacted findings object written to
	// findings.json — one source of truth for machines and humans.
	var redactedFindings map[string]any
	if err := json.Unmarshal([]byte(findingsText), &redactedFindings); err != nil {
		return SkillReportResult{}, err
	}
	htmlText := skillRenderFindingsHTML(plan, decision, redactedFindings, progress)

	manifest := map[string]any{
		"generated_at":       time.Now().UTC().Format(time.RFC3339),
		"skill":              plan.Skill,
		"approval_id":        plan.ID,
		"plan_snapshot":      planData,
		"plan_sha256":        plan.PlanSHA256,
		"decision":           decision,
		"progress":           progress,
		"report": map[string]any{
			"files":             s.reportFiles(plan.Skill),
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

	dir, err := s.newSkillReportDir(plan.Title)
	if err != nil {
		return SkillReportResult{}, err
	}
	files := s.reportFiles(plan.Skill)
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
	_ = db.SetSkillApprovalReportDir(s.db, plan.ID, dir)
	return SkillReportResult{Dir: dir, Files: files, Manifest: filepath.Join(dir, "manifest.json")}, nil
}

// reportFiles returns the declared report allowlist for the skill, falling
// back to the default four files.
func (s *Service) reportFiles(skill string) []string {
	manifest, err := s.skillManifest(skill)
	if err != nil {
		return defaultSkillReportFiles
	}
	return manifest.ReportFiles()
}

// newSkillReportDir creates a fresh timestamped directory under <dataDir>/
// skill-reports/<title>/; O_EXCL on mkdir guarantees history is never overwritten.
func (s *Service) newSkillReportDir(title string) (string, error) {
	root := s.reportsDir
	if root == "" {
		root = platform.GetReportsDir()
	}
	safeTitle := "default"
	if title != "" {
		clean := strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
				return r
			}
			return '-'
		}, title)
		if clean != "" {
			safeTitle = clean
		}
	}
	base := filepath.Join(root, safeTitle)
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
// written to findings.json. All dynamic values are HTML-escaped. The progress
// table renders generic items; sample facts ride in each item's payload JSON.
func skillRenderFindingsHTML(plan db.SkillApprovalRecord, decision map[string]any, findings map[string]any, items []db.SkillApprovalItem) string {
	var b strings.Builder
	b.WriteString("<!doctype html><html lang=\"zh\"><meta charset=\"utf-8\">")
	title := plan.Title
	if title == "" {
		title = plan.Skill
	}
	fmt.Fprintf(&b, "<title>Skill review · %s</title>", html.EscapeString(title))
	b.WriteString("<style>body{font-family:system-ui,sans-serif;margin:24px;color:var(--text,#222)}table{border-collapse:collapse;width:100%%}td,th{border:1px solid #ddd;padding:6px;text-align:left;vertical-align:top}code{font-family:ui-monospace,monospace}</style>")
	fmt.Fprintf(&b, "<h1>Skill review · %s</h1>", html.EscapeString(title))
	fmt.Fprintf(&b, "<p>Card #%d · snapshot SHA256 <code>%s</code> · confirmed: %s</p>",
		plan.ID, html.EscapeString(plan.PlanSHA256), html.EscapeString(skillGetString(decision, "summary")))
	if len(items) > 0 {
		b.WriteString("<h2>Progress</h2><table><tr><th>Item</th><th>Status</th><th>Detail</th></tr>")
		for _, it := range items {
			var payload map[string]string
			_ = json.Unmarshal([]byte(it.PayloadJSON), &payload)
			detail := it.Detail
			if detail == "" {
				detail = payload["commit_sha"]
			}
			fmt.Fprintf(&b, "<tr><td><code>%s</code></td><td>%s</td><td>%s</td></tr>",
				html.EscapeString(it.ItemKey), html.EscapeString(it.Status), html.EscapeString(detail))
		}
		b.WriteString("</table>")
	}
	b.WriteString("<h2>Findings</h2>")
	findingsItems, _ := findings["findings"].([]any)
	if len(findingsItems) == 0 {
		b.WriteString("<p>在已说明范围与方法下未发现可确认问题。</p>")
	} else {
		b.WriteString("<table><tr><th>Severity</th><th>Title</th><th>Location</th><th>Evidence</th><th>Impact</th><th>Fix</th></tr>")
		for _, raw := range findingsItems {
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
