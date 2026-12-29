package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"repotory/internal/db"
)

// PrepareSkillApproval runs the package-declared read-only gate entry script and
// stores its verbatim output as a pending approval card on the generic tables
// (ADR-0099). It never fetches, checks out or reviews anything, and never
// approves the card itself. Inputs are collected from the manifest's declared
// gate.inputs; no concrete package's argument names are hardcoded here.
func (s *Service) PrepareSkillApproval(ctx context.Context, skill string, inputs map[string]string) (db.SkillApprovalRecord, error) {
	manifest, err := s.skillManifest(skill)
	if err != nil {
		return db.SkillApprovalRecord{}, err
	}
	if !manifest.HasGate() {
		return db.SkillApprovalRecord{}, fmt.Errorf("skill %q does not declare an approval gate", skill)
	}
	if inputs == nil {
		inputs = map[string]string{}
	}
	// Validate required declared inputs before running anything.
	for _, in := range manifest.Gate.Inputs {
		if in.Required && strings.TrimSpace(inputs[in.Key]) == "" {
			return db.SkillApprovalRecord{}, fmt.Errorf("required input %q is missing", in.Key)
		}
	}
	// Assemble arguments as --key value pairs in declared order.
	args := make([]string, 0, len(manifest.Gate.Inputs)*2)
	for _, in := range manifest.Gate.Inputs {
		val := strings.TrimSpace(inputs[in.Key])
		if val == "" {
			continue
		}
		args = append(args, "--"+in.Key, val)
	}
	res, err := s.SkillRunScript(ctx, skill, manifest.EntryScript(), args, "approval")
	if err != nil {
		return db.SkillApprovalRecord{}, err
	}
	if res.ExitCode != 0 {
		return db.SkillApprovalRecord{}, fmt.Errorf("gate script exited %d: %s", res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	if res.Truncated {
		return db.SkillApprovalRecord{}, fmt.Errorf("gate script output was truncated; narrow the request")
	}
	var plan map[string]any
	if err := json.Unmarshal([]byte(res.Stdout), &plan); err != nil {
		return db.SkillApprovalRecord{}, fmt.Errorf("gate plan must be a JSON object: %w", err)
	}
	// Existence-only validation of declared fields. Sample field shapes are not
	// enforced here (ADR-0099).
	for _, field := range manifest.Gate.PlanFields {
		if _, ok := plan[field]; !ok {
			return db.SkillApprovalRecord{}, fmt.Errorf("gate plan is missing required field %q", field)
		}
	}
	if net, ok := plan["network_accessed"].(bool); ok && net {
		return db.SkillApprovalRecord{}, fmt.Errorf("gate plan must not report network access")
	}
	canonical, err := json.Marshal(plan)
	if err != nil {
		return db.SkillApprovalRecord{}, err
	}
	inputsJSON, err := json.Marshal(inputs)
	if err != nil {
		return db.SkillApprovalRecord{}, err
	}
	title := strings.TrimSpace(inputs["project"])
	if title == "" {
		title = skill
	}
	id, err := db.InsertSkillApproval(s.db, db.SkillApprovalRecord{
		Skill: skill, Title: title, InputsJSON: string(inputsJSON),
		PlanJSON: string(canonical), PlanSHA256: skillSHA256(string(canonical)),
	})
	if err != nil {
		return db.SkillApprovalRecord{}, err
	}
	return db.GetSkillApproval(s.db, id)
}

// ListSkillApprovals returns recent approval cards, newest first, optionally
// scoped to one skill.
func (s *Service) ListSkillApprovals(skill string, limit int) ([]db.SkillApprovalRecord, error) {
	return db.ListSkillApprovals(s.db, strings.TrimSpace(skill), limit)
}

// ConfirmSkillApproval records the human decision on a pending card. The
// decision is a generic JSON object; per-skill required fields are a manifest
// concern, not a fixed service structure. A card can be decided only once.
func (s *Service) ConfirmSkillApproval(id int64, decision map[string]any) (db.SkillApprovalRecord, error) {
	plan, err := db.GetSkillApproval(s.db, id)
	if err != nil {
		return db.SkillApprovalRecord{}, err
	}
	if plan.Status != "pending" {
		return db.SkillApprovalRecord{}, fmt.Errorf("skill approval %d is already %s", id, plan.Status)
	}
	if decision == nil {
		decision = map[string]any{}
	}
	approved, _ := decision["approved"].(bool)
	stored, err := json.Marshal(decision)
	if err != nil {
		return db.SkillApprovalRecord{}, err
	}
	status := "rejected"
	if approved {
		status = "approved"
	}
	if err := db.DecideSkillApproval(s.db, id, status, string(stored)); err != nil {
		return db.SkillApprovalRecord{}, err
	}
	return db.GetSkillApproval(s.db, id)
}

// hasApprovedApproval reports whether the newest card for the skill is approved.
// A pending or rejected latest card re-locks the package's other scripts; an
// older approved card does not count once a newer card is outstanding.
func (s *Service) hasApprovedApproval(name string) (bool, error) {
	rows, err := db.ListSkillApprovals(s.db, name, 1)
	if err != nil {
		return false, err
	}
	if len(rows) == 0 {
		return false, nil
	}
	return rows[0].Status == "approved", nil
}

// latestApprovedApproval resolves the approved card a report write attaches to.
// A pending/rejected latest card refuses the write, matching cross-round
// re-confirmation.
func (s *Service) latestApprovedApproval(name string) (int64, error) {
	rows, err := db.ListSkillApprovals(s.db, name, 100)
	if err != nil {
		return 0, err
	}
	for _, r := range rows {
		if r.Status == "approved" {
			return r.ID, nil
		}
		return 0, fmt.Errorf("latest approval card #%d for skill %q is %s; confirm it in Settings → Skills before writing the report", r.ID, name, r.Status)
	}
	return 0, fmt.Errorf("no approval card exists for skill %q; prepare one and have the user confirm it in Settings → Skills", name)
}
