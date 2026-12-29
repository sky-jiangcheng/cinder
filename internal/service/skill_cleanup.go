package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"repotory/internal/db"
	"repotory/internal/platform"
)

const skillCleanupPolicyKey = "skill_cleanup_policy"

// SkillCleanupPolicy is the optional scheduled cleanup rule for unused skill
// packages. It is OFF by default: nothing is ever deleted without the user
// flipping Enabled, and even then only idle packages outside the whitelist.
type SkillCleanupPolicy struct {
	Enabled       bool     `json:"enabled"`
	IdleDays      int      `json:"idle_days"`
	OnlyDisabled  bool     `json:"only_disabled"`
	IntervalHours int      `json:"interval_hours"`
	Whitelist     []string `json:"whitelist"`
}

// SkillCleanupCandidate describes one skill that matches the cleanup rule or
// was explicitly selected for batch removal.
type SkillCleanupCandidate struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Enabled      bool   `json:"enabled"`
	AllowScripts bool   `json:"allow_scripts"`
	LastUsedAt   string `json:"last_used_at"`
	CreatedAt    string `json:"created_at"`
	IdleDays     int    `json:"idle_days"`
	Reason       string `json:"reason"`
}

// SkillCleanupResult reports what was moved to the local trash directory.
type SkillCleanupResult struct {
	Cleaned  []string          `json:"cleaned"`
	TrashDir string            `json:"trash_dir"`
	Failed   map[string]string `json:"failed"`
}

// SkillBulkResult reports a batch enable/disable/revoke/cleanup operation.
type SkillBulkResult struct {
	Succeeded []string          `json:"succeeded"`
	Failed    map[string]string `json:"failed"`
	Cleaned   []string          `json:"cleaned,omitempty"`
	TrashDir  string            `json:"trash_dir,omitempty"`
}

func defaultSkillCleanupPolicy() SkillCleanupPolicy {
	return SkillCleanupPolicy{
		Enabled: false, IdleDays: 30, OnlyDisabled: true,
		IntervalHours: 24, Whitelist: []string{},
	}
}

func (s *Service) skillTrashRoot() string {
	if s.skillsDir != "" {
		return filepath.Join(filepath.Dir(s.skillsDir), "skills-trash")
	}
	return filepath.Join(filepath.Dir(platform.GetDbPath()), "skills-trash")
}

// SkillCleanupPolicy returns the persisted policy, normalised so a missing or
// partial config always yields the safe defaults (OFF, 30 days, disabled only).
func (s *Service) SkillCleanupPolicy() (SkillCleanupPolicy, error) {
	p := defaultSkillCleanupPolicy()
	raw, err := db.GetConfig(s.db, skillCleanupPolicyKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		return p, nil
	}
	var wire struct {
		Enabled       *bool    `json:"enabled"`
		IdleDays      *int     `json:"idle_days"`
		OnlyDisabled  *bool    `json:"only_disabled"`
		IntervalHours *int     `json:"interval_hours"`
		Whitelist     []string `json:"whitelist"`
	}
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return p, fmt.Errorf("invalid skill cleanup policy: %w", err)
	}
	if wire.Enabled != nil {
		p.Enabled = *wire.Enabled
	}
	if wire.IdleDays != nil && *wire.IdleDays >= 1 && *wire.IdleDays <= 3650 {
		p.IdleDays = *wire.IdleDays
	}
	if wire.OnlyDisabled != nil {
		p.OnlyDisabled = *wire.OnlyDisabled
	}
	if wire.IntervalHours != nil && *wire.IntervalHours >= 1 && *wire.IntervalHours <= 720 {
		p.IntervalHours = *wire.IntervalHours
	}
	for _, name := range wire.Whitelist {
		if skillNamePattern.MatchString(name) {
			p.Whitelist = append(p.Whitelist, name)
		}
	}
	sort.Strings(p.Whitelist)
	return p, nil
}

// SetSkillCleanupPolicy validates and persists a cleanup policy JSON object.
func (s *Service) SetSkillCleanupPolicy(policyJSON string) (SkillCleanupPolicy, error) {
	trimmed := strings.TrimSpace(policyJSON)
	if trimmed == "" {
		return SkillCleanupPolicy{}, fmt.Errorf("cleanup policy JSON is empty")
	}
	var wire struct {
		Enabled       bool     `json:"enabled"`
		IdleDays      *int     `json:"idle_days"`
		OnlyDisabled  *bool    `json:"only_disabled"`
		IntervalHours *int     `json:"interval_hours"`
		Whitelist     []string `json:"whitelist"`
	}
	if err := json.Unmarshal([]byte(trimmed), &wire); err != nil {
		return SkillCleanupPolicy{}, fmt.Errorf("invalid cleanup policy JSON: %w", err)
	}
	p := defaultSkillCleanupPolicy()
	p.Enabled = wire.Enabled
	if wire.IdleDays != nil {
		p.IdleDays = *wire.IdleDays
	}
	if wire.OnlyDisabled != nil {
		p.OnlyDisabled = *wire.OnlyDisabled
	}
	if wire.IntervalHours != nil {
		p.IntervalHours = *wire.IntervalHours
	}
	p.Whitelist = wire.Whitelist
	if p.IdleDays < 1 || p.IdleDays > 3650 {
		return SkillCleanupPolicy{}, fmt.Errorf("idle_days must be between 1 and 3650")
	}
	if p.IntervalHours < 1 || p.IntervalHours > 720 {
		return SkillCleanupPolicy{}, fmt.Errorf("interval_hours must be between 1 and 720")
	}
	if len(p.Whitelist) > 100 {
		return SkillCleanupPolicy{}, fmt.Errorf("whitelist is limited to 100 skills")
	}
	seen := map[string]bool{}
	clean := []string{}
	for _, name := range p.Whitelist {
		if !skillNamePattern.MatchString(name) {
			return SkillCleanupPolicy{}, fmt.Errorf("invalid whitelist skill name %q", name)
		}
		if !seen[name] {
			seen[name] = true
			clean = append(clean, name)
		}
	}
	sort.Strings(clean)
	p.Whitelist = clean
	raw, err := json.Marshal(p)
	if err != nil {
		return SkillCleanupPolicy{}, err
	}
	if err := db.SetConfig(s.db, skillCleanupPolicyKey, string(raw)); err != nil {
		return SkillCleanupPolicy{}, err
	}
	return p, nil
}

func skillIdleDays(rec db.SkillRecord, now time.Time) int {
	base := rec.LastUsedAt
	if strings.TrimSpace(base) == "" {
		base = rec.CreatedAt
	}
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339} {
		if ts, err := time.Parse(layout, base); err == nil {
			return int(now.Sub(ts).Hours() / 24)
		}
	}
	return 0
}

// SkillCleanupPreview computes the skills that a policy run would remove, or
// resolves an explicit list of names for manual batch removal. Preview is
// read-only and works even when the scheduled switch is off, so users can see
// the blast radius before enabling cleanup.
func (s *Service) SkillCleanupPreview(names []string) ([]SkillCleanupCandidate, error) {
	all, err := db.ListSkills(s.db, false)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]db.SkillRecord, len(all))
	for _, rec := range all {
		byName[rec.Name] = rec
	}
	now := time.Now().UTC()
	out := []SkillCleanupCandidate{}
	if len(names) > 0 {
		for _, name := range names {
			rec, ok := byName[name]
			if !ok {
				continue
			}
			out = append(out, SkillCleanupCandidate{
				Name: rec.Name, Description: rec.Description, Enabled: rec.Enabled,
				AllowScripts: rec.AllowScripts, LastUsedAt: rec.LastUsedAt,
				CreatedAt: rec.CreatedAt, IdleDays: skillIdleDays(rec, now),
				Reason: "manual selection",
			})
		}
		return out, nil
	}
	policy, err := s.SkillCleanupPolicy()
	if err != nil {
		return nil, err
	}
	white := map[string]bool{}
	for _, name := range policy.Whitelist {
		white[name] = true
	}
	for _, rec := range all {
		if white[rec.Name] || (policy.OnlyDisabled && rec.Enabled) {
			continue
		}
		idle := skillIdleDays(rec, now)
		if idle < policy.IdleDays {
			continue
		}
		reason := fmt.Sprintf("idle %d days", idle)
		if policy.OnlyDisabled {
			reason += ", disabled"
		}
		out = append(out, SkillCleanupCandidate{
			Name: rec.Name, Description: rec.Description, Enabled: rec.Enabled,
			AllowScripts: rec.AllowScripts, LastUsedAt: rec.LastUsedAt,
			CreatedAt: rec.CreatedAt, IdleDays: idle, Reason: reason,
		})
	}
	return out, nil
}

// SkillCleanupRun moves matching packages into a timestamped local trash
// directory (<dataDir>/skills-trash/<timestamp>/<name>) and then deletes their
// metadata and writes an audit row. Both manual selections and policy runs use
// this path, so cleanup never irreversibly deletes skill contents.
func (s *Service) SkillCleanupRun(policyMode bool, names []string) (SkillCleanupResult, error) {
	if len(names) > 100 {
		return SkillCleanupResult{}, fmt.Errorf("cleanup is limited to 100 skills per batch")
	}
	candidates, err := s.SkillCleanupPreview(names)
	if err != nil {
		return SkillCleanupResult{}, err
	}
	res := SkillCleanupResult{Cleaned: []string{}, Failed: map[string]string{}}
	if len(candidates) == 0 {
		return res, nil
	}
	trashRoot := s.skillTrashRoot()
	stamp := time.Now().UTC().Format("20060102-150405")
	batchDir := filepath.Join(trashRoot, stamp)
	for i := 1; ; i++ {
		if _, err := os.Stat(batchDir); os.IsNotExist(err) {
			break
		}
		batchDir = filepath.Join(trashRoot, fmt.Sprintf("%s-%d", stamp, i))
	}
	if err := os.MkdirAll(batchDir, 0750); err != nil {
		return res, fmt.Errorf("create skill trash dir: %w", err)
	}
	action := "manual"
	if policyMode {
		action = "auto"
	}
	for _, c := range candidates {
		dir, err := s.skillDir(c.Name)
		if err != nil {
			res.Failed[c.Name] = err.Error()
			continue
		}
		trash := filepath.Join(batchDir, c.Name)
		if err := os.Rename(dir, trash); err != nil {
			res.Failed[c.Name] = err.Error()
			continue
		}
		if err := db.DeleteSkill(s.db, c.Name); err != nil {
			_ = os.Rename(trash, dir)
			res.Failed[c.Name] = err.Error()
			continue
		}
		_ = db.InsertSkillCleanupLog(s.db, db.SkillCleanupLogRecord{
			SkillName: c.Name, Action: action, Reason: c.Reason, TrashPath: trash,
		})
		res.Cleaned = append(res.Cleaned, c.Name)
	}
	res.TrashDir = batchDir
	return res, nil
}

// SkillBulkAction applies one maintenance action to a batch of skills.
func (s *Service) SkillBulkAction(action string, names []string) (SkillBulkResult, error) {
	if len(names) == 0 || len(names) > 100 {
		return SkillBulkResult{}, fmt.Errorf("select between 1 and 100 skills")
	}
	res := SkillBulkResult{Succeeded: []string{}, Failed: map[string]string{}}
	if action == "cleanup" {
		cleaned, err := s.SkillCleanupRun(false, names)
		if err != nil {
			return res, err
		}
		res.Cleaned = cleaned.Cleaned
		res.TrashDir = cleaned.TrashDir
		res.Failed = cleaned.Failed
		for _, n := range cleaned.Cleaned {
			res.Succeeded = append(res.Succeeded, n)
		}
		return res, nil
	}
	for _, name := range names {
		var err error
		switch action {
		case "enable":
			err = s.ToggleSkill(name, true)
		case "disable":
			err = s.ToggleSkill(name, false)
		case "revoke_scripts":
			err = s.ToggleSkillScripts(name, false)
		default:
			return SkillBulkResult{}, fmt.Errorf("unknown bulk action %q", action)
		}
		if err != nil {
			res.Failed[name] = err.Error()
		} else {
			res.Succeeded = append(res.Succeeded, name)
		}
	}
	return res, nil
}

// ListSkillCleanupLog returns recent removal records for the management UI.
func (s *Service) ListSkillCleanupLog(limit int) ([]db.SkillCleanupLogRecord, error) {
	return db.ListSkillCleanupLog(s.db, limit)
}

// startSkillCleanupTicker checks the optional idle-cleanup policy hourly and
// runs it at most once per policy interval. With the default-OFF policy it
// only reads one config key per hour.
func (s *Service) startSkillCleanupTicker() {
	s.bgGo("skill-cleanup", func(ctx context.Context) {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				policy, err := s.SkillCleanupPolicy()
				if err != nil || !policy.Enabled {
					continue
				}
				last, err := db.LatestSkillCleanupAt(s.db)
				if err != nil {
					log.Printf("skill cleanup: read last run: %v", err)
					continue
				}
				if last != "" {
					if ts, err := time.Parse("2006-01-02 15:04:05", last); err == nil &&
						time.Since(ts) < time.Duration(policy.IntervalHours)*time.Hour {
						continue
					}
				}
				res, err := s.SkillCleanupRun(true, nil)
				if err != nil {
					log.Printf("skill cleanup (scheduled): %v", err)
				} else if len(res.Cleaned) > 0 {
					log.Printf("skill cleanup (scheduled): removed %d package(s) to %s", len(res.Cleaned), res.TrashDir)
				}
			}
		}
	})
}
