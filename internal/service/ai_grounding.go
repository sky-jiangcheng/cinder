package service

import (
	"context"
	"regexp"
	"strings"

	"repotory/internal/aitools"
)

// This file is the grounding gate for measurement-shaped questions. The
// pre-fetch (ai_stats_prefetch.go) hands the model authoritative git numbers
// in-band; a successful measurement-tool call is the second, model-driven way
// to ground the same numbers. If NEITHER happened and the answer still asserts
// a number or a roster, the answer is unverified and gets a tail annotation
// rather than passing on as fact. The gate never blocks or rewrites the
// answer - it only makes an ungrounded claim visibly unverified.

// recordingCaller wraps a tool Registry so the service learns which tools the
// model actually SUCCEEDED with. It is created per ask, so the map it fills is
// scoped to one conversation and needs no lock against other asks.
type recordingCaller struct {
	inner *aitools.Registry
	ok    map[string]bool
}

func newRecordingCaller(r *aitools.Registry) *recordingCaller {
	return &recordingCaller{inner: r, ok: map[string]bool{}}
}

// Call satisfies aitools.Caller, the parameter type both loops now take. The
// wrapped Registry still does the actual work; recordingCaller only shadows it
// to note which calls cleared without an error.
func (r *recordingCaller) Call(ctx context.Context, name, args string) (any, error) {
	res, err := r.inner.Call(ctx, name, args)
	if err == nil {
		r.ok[name] = true
	}
	return res, err
}

// succeeded reports whether any of the given tools ran without an error.
func (r *recordingCaller) succeeded(names ...string) bool {
	for _, n := range names {
		if r.ok[n] {
			return true
		}
	}
	return false
}

// measurementTools are the registry tools that actually read live git
// activity. A success on any of them grounds a measurement-shaped answer. The
// browsing tools (list_projects, grep_code, search_notes, ...) are NOT here:
// they can back a roster question but do not measure commit volume, and
// counting them would mark "how many commits" grounded when no number was
// actually read.
var measurementTools = map[string]bool{
	"query_daily_stats":    true,
	"query_project_stats":  true,
	"get_recent_commits":   true,
	"get_heatmap":          true,
	"get_project_stats":    true,
	"get_project_overview": true,
}

// assertPatterns are the reply shapes that count as "the model asserted
// facts": a numeric value, or a multi-item list. A reply that honestly says
// "no data / not scanned" matches neither, so it is excluded from annotation
// for free.
var (
	// digitPattern covers ASCII digits, full-width digits (a CJK input method
	// produces ０-９), and the CJK numeral characters themselves: "三十五次
	// 提交" asserts a number just as "35 次提交" does, and the gate exists for
	// answers written in Chinese. 万/亿/千/百 are numerals on their own; 两 and
	// 半 are excluded on purpose — "两点意见" and "半天" are ordinary prose and
	// would annotate honest qualitative answers.
	digitPattern  = regexp.MustCompile(`[0-9０-９零〇一二三四五六七八九十百千万亿]`)
	bulletPattern = regexp.MustCompile(`(?m)^\s*([-•·*]|\d+\.)\s+\S`)
)

func assertsFacts(reply string) bool {
	if digitPattern.MatchString(reply) {
		return true
	}
	return len(bulletPattern.FindAllString(reply, -1)) >= 2
}

// unverifiedTail is the annotation appended when a measurement-shaped question
// got no live prefetch block and no measurement tool, yet the answer still
// asserts a number or roster.
const unverifiedTail = "\n\nUNVERIFIED: this answer asserts numbers or a roster, but this " +
	"conversation fetched no live git stats and ran no measurement tool. " +
	"Treat the values above as unconfirmed, not fact."

// groundingTail returns the annotation to append to `reply`, or "" when the
// answer is grounded, is not a measurement question, or asserts nothing.
// prefetchBlock is re-read here (cheap, bounded, idempotent within one ask)
// rather than lifted out of evidenceMessages: if it produced a live block the
// model already had authoritative numbers, so the gate stays silent.
func (s *Service) groundingTail(question, reply, prefetchBlock string, rec *recordingCaller) string {
	if !looksLikeStatsQuestion(question) {
		return ""
	}
	if strings.Contains(prefetchBlock, "Live measurements") {
		return ""
	}
	if rec.succeeded(measurementToolNames()...) {
		return ""
	}
	if !assertsFacts(reply) {
		return ""
	}
	return unverifiedTail
}

func measurementToolNames() []string {
	names := make([]string, 0, len(measurementTools))
	for n := range measurementTools {
		names = append(names, n)
	}
	return names
}
