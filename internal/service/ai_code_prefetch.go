package service

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"repotory/internal/db"
)

// This file is the code-intent pre-fetch for the AI chat console — the code
// counterpart of ai_stats_prefetch.go. Same philosophy, harder detection:
// the configured model (especially free reasoning models) frequently does NOT
// call grep_code. Observed 2026-12-22: an ask about a freshly pushed symbol on
// the fix-union branch came back with "the tool sees another branch's working
// copy" — a guess, not a tool result — even though the symbol was on disk and
// grep_code finds it deterministically. A tool the model may or may not call
// is not a code-grounding guarantee.
//
// So for code-shaped questions the SERVER runs grep itself, before the model
// is asked anything, and drops the live hits into the system prompt as an
// authoritative block. The model's job shrinks from "operate grep_code, then
// read the tree, then locate the symbol" to "read the matched lines out loud".
// The tool registry stays available for follow-ups this prefetch does not
// cover (a symbol the model wants to widen, a second read_source_file, etc.).
//
// Hard constraint: NO index. Hits come from the same live working-tree walk
// grep_code uses, so a just-pushed symbol is immediately visible. An index
// would reintroduce exactly the staleness this design exists to avoid.

// codeIntentMarkers are the phrases that signal a question is ABOUT code
// behaviour rather than about commit counts or knowledge notes. Kept broad
// here because the SECOND gate (a symbol-like token, below) is what keeps
// false positives cheap — a marker alone is not enough to trigger a sweep.
var codeIntentMarkers = []string{
	"这段", "这段代码", "实现", "定义", "调用", "哪里", "在哪", "为什么这样写",
	"为什么这么写", "逻辑", "函数", "方法", "类", "接口", "报错", "源码", "代码",
	"怎么实现", "如何写", "源码里", "这段代码", "找一下", "查一下", "看下", "看一下",
	"implement", "define", "where is", "call site", "why does", "source code",
	"function", "method", "class ", "find the", "locate",
}

// codeIntentNegatives retire meta-questions ABOUT code that are not asks to
// read a specific symbol: "代码规范怎么写" is a convention question, not a
// "read this function" ask. Mirrors statsIntentNegatives' role.
var codeIntentNegatives = []string{
	"代码规范", "编码规范", "代码风格", "怎么写比较好", "提交规范",
	"commit message", "commit convention", "code style", "coding standard",
	"best practice", "最佳实践",
}

// looksLikeCodeQuestion reports whether a question asks to read/explain a
// specific piece of source. Purely textual by design: it runs on every ask,
// so it must not touch the DB, the network, or the model. Both conditions must
// hold — an intent marker AND at least one symbol-like token — so ordinary
// chatter and stats questions never trigger a full-tree grep.
func looksLikeCodeQuestion(question string) bool {
	q := strings.ToLower(strings.TrimSpace(question))
	if q == "" {
		return false
	}
	matched := false
	for _, m := range codeIntentMarkers {
		if strings.Contains(q, m) {
			matched = true
			break
		}
	}
	if !matched {
		return false
	}
	for _, n := range codeIntentNegatives {
		if strings.Contains(q, n) {
			return false
		}
	}
	return len(extractCodeTokens(question)) > 0
}

// codeTokenPatterns recognises symbol-like tokens in a question, in priority
// order. Quoted tokens are captured separately below (they are the strongest
// signal — the user explicitly named them). The rest:
//   - qualified names: com.fg.gbpay.portal.controller.FaceIdController
//   - filenames:      FaceIdController.java / getToken.go
//   - camelCase:      createCbVirtualCustomer / getToken / FaceIdController
//   - snake_case:     safe_cst_face_id
var (
	qualifiedNameRE = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*){2,}`)
	sourceFileRE    = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*\.(go|java|kt|kts|ts|tsx|js|jsx|py|rb|rs|swift|php|c|cpp|h|cs|scala)\b`)
	camelCaseRE     = regexp.MustCompile(`[A-Za-z][A-Za-z0-9]*[A-Z][A-Za-z0-9]*`)
	snakeCaseRE     = regexp.MustCompile(`[a-z][a-z0-9]*(_[a-z0-9]+){1,}`)
	quotedRE        = regexp.MustCompile("`([^`]+)`|\u201c([^\u201d]+)\u201d|\"([^\"]+)\"")
)

// extractCodeTokens pulls candidate grep patterns out of a question,
// de-duplicated, order-preserving, capped at codePrefetchMaxTokens. Quoted
// tokens rank first (explicit user intent), then source filenames, qualified
// names, camelCase, snake_case. Common English words and pure digits are
// filtered so "why does this work" does not yield a "does" grep.
func extractCodeTokens(question string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(tok string) {
		tok = strings.Trim(tok, " \t\r\n`'\"")
		if len(tok) < 4 || seen[tok] || codeStopWords[strings.ToLower(tok)] {
			return
		}
		// A token made only of digits/underscores is not a symbol.
		letters := 0
		for _, r := range tok {
			if unicode.IsLetter(r) {
				letters++
			}
		}
		if letters == 0 {
			return
		}
		// A token already covered by a longer selected one (e.g. the
		// FaceIdController inside FaceIdController.java) adds no new grep
		// and would burn one of the three token slots — drop it.
		for _, prev := range out {
			if strings.Contains(strings.ToLower(prev), strings.ToLower(tok)) {
				return
			}
		}
		seen[tok] = true
		out = append(out, tok)
	}

	// Quoted spans first.
	for _, m := range quotedRE.FindAllStringSubmatch(question, -1) {
		for _, g := range m[1:] {
			if g != "" {
				add(g)
			}
		}
	}
	// Then filenames, qualified names, camelCase, snake_case.
	for _, re := range []*regexp.Regexp{sourceFileRE, qualifiedNameRE, camelCaseRE, snakeCaseRE} {
		for _, tok := range re.FindAllString(question, -1) {
			add(tok)
			if len(out) >= codePrefetchMaxTokens {
				return out
			}
		}
	}
	if len(out) > codePrefetchMaxTokens {
		out = out[:codePrefetchMaxTokens]
	}
	return out
}

// codeStopWords are English words that match camel/snake patterns but are
// never useful grep patterns on their own.
var codeStopWords = map[string]bool{
	"does": true, "doesnot": true, "this": true, "that": true, "with": true,
	"from": true, "have": true, "will": true, "why": true, "how": true,
	"what": true, "when": true, "where": true, "which": true, "there": true,
	"their": true, "because": true, "about": true, "after": true, "before": true,
	"through": true, "between": true, "class": true, "method": true, "function": true,
}

const (
	codePrefetchMaxTokens  = 3    // at most this many symbols from one question
	codePrefetchMaxMatches = 8    // verbatim hits shown per symbol
	codePrefetchMaxBytes   = 4096 // hard budget for the whole injected block
)

// prefetchCodeBlock greps the working tree for the symbols named in a
// code-shaped question and renders the hits as a system-prompt block.
//
// Scope: ONLY projectID > 0. An unscoped ask fans out over every known project
// (a codebase can hold a hundred repos); a full-tree grep there is too costly
// and too noisy, so the unscoped case degrades to the existing tool loop on
// purpose. Within a project, the repos are resolved from its root path using
// the SAME resolution grep_code uses (repoRoots → resolveStatsRepoPaths), so
// a multi-repo root (e.g. CBiUnion's 14 sub-repos) is all searched.
//
// Errors degrade per repo — a repo that fails to walk reports nothing rather
// than failing the ask. An empty string means "not a code question / no hits":
// the caller then sends the prompt exactly as before.
func (s *Service) prefetchCodeBlock(ctx context.Context, projectID int64, question string) string {
	if projectID <= 0 || !looksLikeCodeQuestion(question) {
		return ""
	}
	project, err := db.GetProjectByID(s.db, projectID)
	if err != nil || project == nil || strings.TrimSpace(project.RootPath) == "" {
		return ""
	}
	tokens := extractCodeTokens(question)
	if len(tokens) == 0 {
		return ""
	}
	roots, err := s.repoRoots(ctx, project.RootPath)
	if err != nil || len(roots) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("\n\nLive source hits (grepped from the working tree just now; authoritative for ")
	b.WriteString("what the code currently says). Read these as the current source, and do not claim ")
	b.WriteString("a symbol is missing when it is listed here, or that a path is different from what ")
	b.WriteString("is shown:\n")

	shown := 0
	budgetHit := false
	for _, tok := range tokens {
		if shown >= codePrefetchMaxTokens*codePrefetchMaxMatches || budgetHit {
			break
		}
		tokShown := 0
		for _, root := range roots {
			if tokShown >= codePrefetchMaxMatches {
				break
			}
			res, gerr := s.toolGrepCode(ctx, map[string]any{
				"repo_path": root,
				"pattern":   tok,
				"file_glob": "",
			})
			if gerr != nil {
				continue
			}
			m, ok := res.(map[string]any)
			if !ok {
				continue
			}
			matches, _ := m["matches"].([]string)
			repoName := filepath.Base(root)
			for _, line := range matches {
				if tokShown >= codePrefetchMaxMatches {
					break
				}
				candidate := fmt.Sprintf("- [%s] %s/%s\n", tok, repoName, line)
				if b.Len()+len(candidate) > codePrefetchMaxBytes {
					budgetHit = true
					break
				}
				b.WriteString(candidate)
				tokShown++
				shown++
			}
			if budgetHit {
				break
			}
		}
	}
	if shown == 0 {
		return ""
	}
	b.WriteString("(These are verbatim matches; read the file around a hit with read_source_file if you need the full function.)\n")
	return b.String()
}
