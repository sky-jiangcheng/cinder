package service

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Default report allowlist when the manifest does not declare one (ADR-0099).
var defaultSkillReportFiles = []string{"index.html", "findings.json", "coverage.csv", "manifest.json"}

// Default progress stages when the manifest does not declare a progress set.
var defaultSkillStages = []string{"pending", "in_progress", "reviewed", "blocked"}

// SkillManifestInput declares one precheck argument the gate collects from the
// user or the model. Type is file / dir / text.
type SkillManifestInput struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
}

// SkillManifestGate declares the optional human approval gate for a package.
// Absent Gate means the package has no approval gate at all.
type SkillManifestGate struct {
	EntryScript string              `json:"entry_script"`
	Inputs      []SkillManifestInput `json:"inputs"`
	PlanFields  []string            `json:"plan_fields"`
}

// SkillManifestProgress declares how progress items are labelled and staged.
type SkillManifestProgress struct {
	ItemLabel string   `json:"item_label"`
	Stages    []string `json:"stages"`
}

// SkillManifestReport declares the report artifact allowlist.
type SkillManifestReport struct {
	Files []string `json:"files"`
}

// SkillManifest is the package-declared capability profile read from the
// `cinder` frontmatter key (ADR-0099). Every field is optional; an empty
// manifest means no gate, no external action, default stages and default report
// files.
type SkillManifest struct {
	Gate     *SkillManifestGate     `json:"gate,omitempty"`
	External string                 `json:"external,omitempty"`
	Progress *SkillManifestProgress `json:"progress,omitempty"`
	Report   *SkillManifestReport    `json:"report,omitempty"`
}

// HasGate reports whether the package declares an approval gate.
func (m SkillManifest) HasGate() bool {
	return m.Gate != nil && strings.TrimSpace(m.Gate.EntryScript) != ""
}

// EntryScript returns the declared gate entry script, or "" when no gate.
func (m SkillManifest) EntryScript() string {
	if !m.HasGate() {
		return ""
	}
	return strings.TrimSpace(m.Gate.EntryScript)
}

// ReportFiles returns the declared report allowlist, or the default set.
func (m SkillManifest) ReportFiles() []string {
	if m.Report != nil && len(m.Report.Files) > 0 {
		return m.Report.Files
	}
	return defaultSkillReportFiles
}

// Stages returns the declared progress stages, or the default set.
func (m SkillManifest) Stages() []string {
	if m.Progress != nil && len(m.Progress.Stages) > 0 {
		return m.Progress.Stages
	}
	return defaultSkillStages
}

// ItemLabel returns the declared progress item label, or a generic default.
func (m SkillManifest) ItemLabel() string {
	if m.Progress != nil && strings.TrimSpace(m.Progress.ItemLabel) != "" {
		return strings.TrimSpace(m.Progress.ItemLabel)
	}
	return "item"
}

// parseSkillManifest reads the optional `cinder` key from the SKILL.md
// frontmatter. The value is an inline JSON string (standard library parse, no
// YAML dependency). A missing or empty `cinder` key yields an empty manifest,
// which is the default no-gate profile.
func parseSkillManifest(skillMD string) (SkillManifest, error) {
	var manifest SkillManifest
	block, ok := frontmatterBlock(skillMD)
	if !ok {
		return manifest, nil
	}
	scanner := bufio.NewScanner(strings.NewReader(block))
	for scanner.Scan() {
		line := scanner.Text()
		key, val, found := strings.Cut(line, ":")
		if !found || strings.TrimSpace(key) != "cinder" {
			continue
		}
		raw := strings.Trim(strings.TrimSpace(val), `"'`)
		if raw == "" {
			return manifest, nil
		}
		if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
			return manifest, fmt.Errorf("SKILL.md cinder manifest is invalid JSON: %w", err)
		}
		return manifest, nil
	}
	return manifest, scanner.Err()
}

// frontmatterBlock returns the text between the leading `---` fence and its
// closing fence, ok=false when there is no valid frontmatter block.
func frontmatterBlock(skillMD string) (string, bool) {
	scanner := bufio.NewScanner(strings.NewReader(skillMD))
	if !scanner.Scan() || strings.TrimSpace(scanner.Text()) != "---" {
		return "", false
	}
	var lines []string
	closed := false
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == "---" {
			closed = true
			break
		}
		lines = append(lines, scanner.Text())
	}
	if !closed {
		return "", false
	}
	return strings.Join(lines, "\n"), true
}

// skillManifest reads and parses the package-declared capability profile from
// the package SKILL.md. A missing or unreadable profile degrades to an empty
// (no-gate) manifest rather than failing the skill.
func (s *Service) skillManifest(name string) (SkillManifest, error) {
	dir, err := s.skillDir(name)
	if err != nil {
		return SkillManifest{}, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return SkillManifest{}, err
	}
	return parseSkillManifest(string(data))
}