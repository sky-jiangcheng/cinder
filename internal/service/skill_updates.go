package service

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strings"

	"repotory/internal/db"
)

const skillGitUpdatesConfigKey = "skill_git_updates"

// Default review stages. The manifest may declare a different set via
// progress.stages; until that is threaded into the set-progress gate the
// default set below stays the accepted vocabulary (ADR-0099).
var skillReviewStatuses = map[string]bool{
	"pending": true, "in_progress": true, "reviewed": true, "blocked": true,
}

// SkillGitUpdatesEnabled reports the global default-off opt-in for controlled
// external Fetch/Checkout (S3 #11). Absent or anything other than "1" means OFF.
func (s *Service) SkillGitUpdatesEnabled() bool {
	v, err := db.GetConfig(s.db, skillGitUpdatesConfigKey)
	return err == nil && v == "1"
}

// SetSkillGitUpdatesEnabled flips the global opt-in. It never fetches or checks
// out anything by itself.
func (s *Service) SetSkillGitUpdatesEnabled(enabled bool) error {
	v := "0"
	if enabled {
		v = "1"
	}
	return s.UpdateConfig(skillGitUpdatesConfigKey, v)
}

// planItemKeys extracts the declared work-item keys from a plan snapshot. The
// generic model does not fix the items array's name; this transitional reader
// recognises the current sample's `repositories[].repo` shape. A later sample
// with a different shape should replace this with a manifest-declared items
// path (ADR-0099).
func planItemKeys(planJSON string) []string {
	var planData map[string]any
	if json.Unmarshal([]byte(planJSON), &planData) != nil {
		return nil
	}
	for _, key := range []string{"repositories", "items"} {
		rows, _ := planData[key].([]any)
		keys := make([]string, 0, len(rows))
		for _, raw := range rows {
			row, _ := raw.(map[string]any)
			if name := skillGetString(row, "repo"); name != "" {
				keys = append(keys, name)
			} else if name := skillGetString(row, "item_key"); name != "" {
				keys = append(keys, name)
			}
		}
		if len(keys) > 0 {
			return keys
		}
	}
	return nil
}

// gitApprovedTarget resolves one item's local path and human-approved target
// for the git provider. The approved target lives in the decision JSON and
// the local path in the plan snapshot; these are git-provider facts, not
// generic approval columns (ADR-0099).
func gitApprovedTarget(plan db.SkillApprovalRecord, itemKey string) (localPath, target string, err error) {
	if plan.Status != "approved" {
		return "", "", fmt.Errorf("approval card %d is not approved", plan.ID)
	}
	var planData, decision map[string]any
	if err := json.Unmarshal([]byte(plan.PlanJSON), &planData); err != nil {
		return "", "", err
	}
	if err := json.Unmarshal([]byte(plan.DecisionJSON), &decision); err != nil {
		return "", "", err
	}
	branches, _ := decision["branches"].(map[string]any)
	target = strings.TrimSpace(skillGetString(branches, itemKey))
	if target == "" {
		// Provider-neutral decision keys may carry the approved target directly.
		targets, _ := decision["targets"].(map[string]any)
		target = strings.TrimSpace(skillGetString(targets, itemKey))
	}
	if target == "" {
		return "", "", fmt.Errorf("no approved target for %s in card %d", itemKey, plan.ID)
	}
	for _, key := range []string{"repositories", "items"} {
		for _, raw := range planData[key].([]any) {
			row, _ := raw.(map[string]any)
			if skillGetString(row, "repo") != itemKey && skillGetString(row, "item_key") != itemKey {
				continue
			}
			localPath = skillGetString(row, "local_path")
			if localPath == "" {
				return "", "", fmt.Errorf("no local_path for %s in card %d", itemKey, plan.ID)
			}
			if exists, _ := row["git_exists"].(bool); !exists {
				return "", "", fmt.Errorf("%s has no local git repository", itemKey)
			}
			return localPath, target, nil
		}
	}
	return "", "", fmt.Errorf("item %s is not in approval card %d", itemKey, plan.ID)
}

// SkillControlledUpdate runs one human-gated Fetch or Checkout for a single
// item of an approved card. Disabled by default; on any failure the item is
// marked "blocked" and audited, never rolled back to master/main.
func (s *Service) SkillControlledUpdate(ctx context.Context, planID int64, itemKey, action string) (db.SkillExternalAudit, error) {
	action = strings.TrimSpace(action)
	if action != "fetch" && action != "checkout" {
		return db.SkillExternalAudit{}, fmt.Errorf("action must be fetch or checkout")
	}
	record := db.SkillExternalAudit{ApprovalID: planID, ItemKey: itemKey, Action: action, Provider: "git", Status: "blocked"}
	fail := func(err error) (db.SkillExternalAudit, error) {
		record.Detail = err.Error()
		_ = db.InsertSkillExternalAudit(s.db, record)
		_ = db.UpsertSkillApprovalItem(s.db, db.SkillApprovalItem{
			ApprovalID: planID, ItemKey: itemKey, Status: "blocked", Detail: record.Detail,
		})
		return record, err
	}
	if !s.SkillGitUpdatesEnabled() {
		return fail(fmt.Errorf("controlled external updates are disabled; enable them in Settings first"))
	}
	plan, err := db.GetSkillApproval(s.db, planID)
	if err != nil {
		return fail(err)
	}
	localPath, target, err := gitApprovedTarget(plan, itemKey)
	if err != nil {
		return fail(err)
	}
	record.Target = target
	var runErr error
	if action == "fetch" {
		runErr = s.git.ControlledFetch(ctx, localPath, target)
	} else {
		runErr = s.git.ControlledCheckout(ctx, localPath, target)
	}
	if runErr != nil {
		return fail(runErr)
	}
	detail := action + " " + target
	record.Status = "ok"
	record.Detail = detail
	if err := db.InsertSkillExternalAudit(s.db, record); err != nil {
		return record, err
	}
	if err := db.UpsertSkillApprovalItem(s.db, db.SkillApprovalItem{
		ApprovalID: planID, ItemKey: itemKey, Status: "in_progress", Detail: detail,
	}); err != nil {
		return record, err
	}
	return record, nil
}

// ListSkillExternalAudits returns the controlled external-action audit trail
// for one card, newest first.
func (s *Service) ListSkillExternalAudits(planID int64, limit int) ([]db.SkillExternalAudit, error) {
	return db.ListSkillExternalAudits(s.db, planID, limit)
}

// SkillListApprovalItems returns the persisted progress items for an approved
// card. Items are generic work units; their review status and any sample facts
// ride the generic status/detail/payload columns.
func (s *Service) SkillListApprovalItems(planID int64) ([]db.SkillApprovalItem, error) {
	plan, err := db.GetSkillApproval(s.db, planID)
	if err != nil {
		return nil, err
	}
	if plan.Status != "approved" {
		return nil, fmt.Errorf("approval card %d is not approved", planID)
	}
	return db.ListSkillApprovalItems(s.db, planID)
}

// SetSkillApprovalItem records one item's review state (S3 #12). Only an
// approved card can carry progress, and every item must belong to that card.
func (s *Service) SetSkillApprovalItem(planID int64, itemKey, reviewStatus, commitSHA, note string) ([]db.SkillApprovalItem, error) {
	reviewStatus = strings.TrimSpace(reviewStatus)
	if !skillReviewStatuses[reviewStatus] {
		return nil, fmt.Errorf("invalid review status %q", reviewStatus)
	}
	plan, err := db.GetSkillApproval(s.db, planID)
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, k := range planItemKeys(plan.PlanJSON) {
		allowed[k] = true
	}
	if !allowed[itemKey] {
		return nil, fmt.Errorf("item %s is not in approval card %d", itemKey, planID)
	}
	payload := map[string]string{}
	if existing, err := db.ListSkillApprovalItems(s.db, planID); err == nil {
		for _, it := range existing {
			if it.ItemKey != itemKey {
				continue
			}
			_ = json.Unmarshal([]byte(it.PayloadJSON), &payload)
		}
	}
	if strings.TrimSpace(commitSHA) != "" {
		payload["commit_sha"] = strings.TrimSpace(commitSHA)
	}
	payloadJSON, _ := json.Marshal(payload)
	if err := db.UpsertSkillApprovalItem(s.db, db.SkillApprovalItem{
		ApprovalID: planID, ItemKey: itemKey, Status: reviewStatus,
		Detail: strings.TrimSpace(note), PayloadJSON: string(payloadJSON),
	}); err != nil {
		return nil, err
	}
	return s.SkillListApprovalItems(planID)
}

// ResumeSkillApproval summarises interrupted work from the persisted progress
// items (S3 #12). No git or source operation is performed: the caller decides
// what to run next from the remaining items.
func (s *Service) ResumeSkillApproval(planID int64) (map[string]any, error) {
	rows, err := s.SkillListApprovalItems(planID)
	if err != nil {
		return nil, err
	}
	plan, err := db.GetSkillApproval(s.db, planID)
	if err != nil {
		return nil, err
	}
	var decision map[string]any
	if err := json.Unmarshal([]byte(plan.DecisionJSON), &decision); err != nil {
		return nil, err
	}
	targets, _ := decision["branches"].(map[string]any)
	if targets == nil {
		targets, _ = decision["targets"].(map[string]any)
	}
	remaining := []map[string]any{}
	blocked := []string{}
	reviewed := 0
	for _, r := range rows {
		var payload map[string]string
		_ = json.Unmarshal([]byte(r.PayloadJSON), &payload)
		if r.Status == "reviewed" {
			reviewed++
			continue
		}
		remaining = append(remaining, map[string]any{
			"item_key":      r.ItemKey,
			"target":        skillGetString(targets, r.ItemKey),
			"review_status": r.Status,
			"commit_sha":    payload["commit_sha"],
			"note":          r.Detail,
		})
		if r.Status == "blocked" {
			blocked = append(blocked, r.ItemKey)
		}
	}
	return map[string]any{
		"approval_id": planID, "total": len(rows), "reviewed": reviewed,
		"remaining": remaining, "blocked": blocked,
	}, nil
}

// skillCoverageCSV derives coverage.csv from the persisted progress items.
// CSV cells are escaped (and formulas neutralised) before writing.
func (s *Service) skillCoverageCSV(planID int64, rows []db.SkillApprovalItem) (string, error) {
	plan, err := db.GetSkillApproval(s.db, planID)
	if err != nil {
		return "", err
	}
	var decision map[string]any
	if err := json.Unmarshal([]byte(plan.DecisionJSON), &decision); err != nil {
		return "", err
	}
	targets, _ := decision["branches"].(map[string]any)
	if targets == nil {
		targets, _ = decision["targets"].(map[string]any)
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	safe := func(v string) string {
		v = strings.TrimSpace(v)
		if strings.HasPrefix(v, "=") || strings.HasPrefix(v, "+") || strings.HasPrefix(v, "-") || strings.HasPrefix(v, "@") {
			return "'" + v
		}
		return v
	}
	if err := w.Write([]string{"item_key", "target", "review_status", "commit_sha", "note"}); err != nil {
		return "", err
	}
	for _, r := range rows {
		var payload map[string]string
		_ = json.Unmarshal([]byte(r.PayloadJSON), &payload)
		if err := w.Write([]string{
			safe(r.ItemKey), safe(skillGetString(targets, r.ItemKey)), safe(r.Status),
			safe(payload["commit_sha"]), safe(r.Detail),
		}); err != nil {
			return "", err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", err
	}
	return b.String(), nil
}
