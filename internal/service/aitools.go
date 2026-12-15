package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"repotory/internal/aitools"
	"repotory/internal/scanner"
	"strings"
	"unicode/utf8"

	"repotory/internal/db"
	"repotory/internal/stats"
)

// registerDashboardTools registers the tools that surface the dashboard's
// code-stats and project-listing capabilities to the AI conversation.
func (s *Service) registerDashboardTools(reg *aitools.Registry) {
	reg.Register(
		"query_daily_stats",
		"Query daily code-change stats (commits, files changed, lines added/deleted) for a repository or all repositories under a directory on a given date. CALL THIS for any question about commit counts, lines changed, 'yesterday's commits', or activity on a date — do NOT use notes or memory for numeric questions. Returns per-repo and totalled stats.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"repo_path": map[string]any{"type": "string", "description": "Absolute path to a Git repository, or a directory: all Git repositories beneath it are discovered, de-duplicated and summed"},
				"date":      map[string]any{"type": "string", "description": "Date in YYYY-MM-DD format"},
				"author":    map[string]any{"type": "string", "description": "Optional Git author filter"},
			},
			"required": []string{"repo_path", "date"},
		},
		s.toolQueryDailyStats,
	)
	reg.Register(
		"list_projects",
		"List all known projects in Cinder, with names, root paths and repository counts. CALL THIS FIRST when a stats question names a project but not its ID, to resolve project_id for get_project_stats / get_recent_commits / get_heatmap.",
		map[string]any{"type": "object", "properties": map[string]any{}},
		s.toolListProjects,
	)
	reg.Register(
		"get_project_stats",
		"Get aggregated daily code-change stats (commits, lines) for one project on a given date. CALL THIS for numeric questions about a specific project's activity — resolve project_id with list_projects first. Do not answer from notes or memory.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"project_id": map[string]any{"type": "number", "description": "Project ID (from list_projects)"},
				"date":       map[string]any{"type": "string", "description": "Date in YYYY-MM-DD format"},
			},
			"required": []string{"project_id", "date"},
		},
		s.toolGetProjectStats,
	)
	reg.Register(
		"search_notes",
		"Search the local knowledge base (notes and pages) for qualitative context: decisions, rationale, past discussions. Do NOT use for numeric or date questions (commits, lines, counts) — those need the stats tools; notes do not contain commit data.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":      map[string]any{"type": "string", "description": "The search query"},
				"project_id": map[string]any{"type": "number", "description": "Optional project ID to scope the search"},
			},
			"required": []string{"query"},
		},
		s.toolSearchNotes,
	)
}

// dailyStatsScanDepth bounds directory expansion. A project root usually holds
// repos one or two levels down; four is deep enough for nested monorepos while
// scanner.MaxEntries still caps the walk.
const dailyStatsScanDepth = 4

func (s *Service) toolQueryDailyStats(ctx context.Context, args map[string]any) (any, error) {
	repoPath, _ := args["repo_path"].(string)
	date, _ := args["date"].(string)
	author, _ := args["author"].(string)
	if repoPath == "" {
		return nil, fmt.Errorf("repo_path is required")
	}
	if date == "" {
		date = s.git.GetYesterdayDate()
	}
	if err := s.git.ValidateDate(date); err != nil {
		return nil, fmt.Errorf("invalid date %q: %w", date, err)
	}

	paths, err := resolveStatsRepoPaths(ctx, repoPath)
	if err != nil {
		return nil, err
	}

	perRepo := make([]map[string]any, 0, len(paths))
	total := &stats.Result{}
	for _, p := range paths {
		res, err := stats.QueryStats(p, date, author)
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", p, err)
		}
		if res == nil {
			continue
		}
		total.FilesChanged += res.FilesChanged
		total.LinesAdded += res.LinesAdded
		total.LinesDeleted += res.LinesDeleted
		total.Commits += res.Commits
		perRepo = append(perRepo, map[string]any{
			"repo_path":     p,
			"files_changed": res.FilesChanged,
			"lines_added":   res.LinesAdded,
			"lines_deleted": res.LinesDeleted,
			"commits":       res.Commits,
		})
	}

	return map[string]any{
		"repo_path":     repoPath,
		"date":          date,
		"author":        author,
		"repo_count":    len(perRepo),
		"repos":         perRepo,
		"files_changed": total.FilesChanged,
		"lines_added":   total.LinesAdded,
		"lines_deleted": total.LinesDeleted,
		"commits":       total.Commits,
	}, nil
}

// resolveStatsRepoPaths turns repo_path into a de-duplicated list of actual
// git repositories. A path that is itself a repo stays a single-element list
// (exact old behaviour); a directory expands to every git repo beneath it.
// 找不到任何仓库时返回明确 error —— 不能让工具把「范围里没有仓库」伪装成
// 「这些仓库今天 0 提交」。
func resolveStatsRepoPaths(ctx context.Context, repoPath string) ([]string, error) {
	abs, err := filepath.Abs(repoPath)
	if err != nil {
		return nil, fmt.Errorf("invalid repo_path %q: %w", repoPath, err)
	}
	if info, statErr := os.Stat(filepath.Join(abs, ".git")); statErr == nil && info.IsDir() {
		return []string{abs}, nil
	}

	found, err := scanner.ScanRepositories(ctx, []string{abs}, dailyStatsScanDepth)
	if err != nil {
		return nil, fmt.Errorf("scan repositories under %q: %w", repoPath, err)
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("no git repository found at or under %q — pass a repository path or a directory containing one", repoPath)
	}

	// scanner walks one root so paths are unique by construction, but de-dup
	// anyway: overlapping roots or symlinked trees must never double-count a
	// repo's commits in the aggregate.
	seen := make(map[string]bool, len(found))
	paths := make([]string, 0, len(found))
	for _, r := range found {
		clean := filepath.Clean(r.Path)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		paths = append(paths, clean)
	}
	return paths, nil
}

func (s *Service) toolListProjects(ctx context.Context, _ map[string]any) (any, error) {
	projects, err := db.GetAllProjects(s.db)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(projects))
	for _, p := range projects {
		repos, _ := db.GetRepositoriesByProjectID(s.db, p.ID)
		out = append(out, map[string]any{
			"project_id": p.ID,
			"name":       p.Name,
			"root_path":  p.RootPath,
			"repo_count": len(repos),
			"is_starred": p.IsStarred,
			"collected":  p.Collected,
		})
	}
	return out, nil
}

func (s *Service) toolGetProjectStats(ctx context.Context, args map[string]any) (any, error) {
	projectID := int64(0)
	if v, ok := args["project_id"].(float64); ok {
		projectID = int64(v)
	}
	date, _ := args["date"].(string)
	if projectID == 0 {
		return nil, fmt.Errorf("project_id is required")
	}
	if date == "" {
		date = s.git.GetYesterdayDate()
	}
	if err := s.git.ValidateDate(date); err != nil {
		return nil, fmt.Errorf("invalid date %q: %w", date, err)
	}
	statsList, err := db.GetStatsByProject(s.db, projectID, date)
	if err != nil {
		return nil, err
	}
	repos, _ := db.GetRepositoriesByProjectID(s.db, projectID)
	project, err := db.GetProjectByID(s.db, projectID)
	if err != nil {
		return nil, err
	}
	var totalAdded, totalDeleted, totalFiles int
	authorStats := make(map[string]map[string]int)
	for _, st := range statsList {
		totalAdded += st.LinesAdded
		totalDeleted += st.LinesDeleted
		totalFiles += st.FilesChanged
		if authorStats[st.Author] == nil {
			authorStats[st.Author] = map[string]int{}
		}
		authorStats[st.Author]["lines_added"] += st.LinesAdded
		authorStats[st.Author]["lines_deleted"] += st.LinesDeleted
		authorStats[st.Author]["files_changed"] += st.FilesChanged
	}
	repoList := make([]map[string]any, 0, len(repos))
	for _, r := range repos {
		repoList = append(repoList, map[string]any{
			"repo_id": r.ID,
			"path":    r.Path,
			"name":    r.Path,
		})
	}
	return map[string]any{
		"project_id":   projectID,
		"project_name": project.Name,
		"date":         date,
		"total": map[string]any{
			"lines_added":   totalAdded,
			"lines_deleted": totalDeleted,
			"files_changed": totalFiles,
		},
		"by_author": authorStats,
		"repos":     repoList,
	}, nil
}

func (s *Service) toolSearchNotes(ctx context.Context, args map[string]any) (any, error) {
	query, _ := args["query"].(string)
	if query == "" {
		return nil, fmt.Errorf("query is required")
	}
	projectID := int64(0)
	if v, ok := args["project_id"].(float64); ok {
		projectID = int64(v)
	}
	hits, err := s.SearchAll(ctx, query)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(hits))
	for _, h := range hits {
		if projectID > 0 && h.ProjectID != projectID {
			continue
		}
		out = append(out, map[string]any{
			"id":         h.ID,
			"type":       h.Type,
			"title":      h.Title,
			"snippet":    h.Snippet,
			"project_id": h.ProjectID,
			"rank":       h.Rank,
		})
		if len(out) >= 10 {
			break
		}
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Tool-calling loop for AskAI / AskAIWithEvidence
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Additional dashboard tools
// ---------------------------------------------------------------------------

// registerDashboardToolsExtra registers the additional dashboard tools,
// including the batch-project query tool used when a user picks several
// projects.
func (s *Service) registerDashboardToolsExtra(reg *aitools.Registry) {
	reg.Register(
		"get_recent_commits",
		"Get the most recent commits across one project's repositories, newest first. Returns hash, time, message, author and branch per commit.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"project_id": map[string]any{"type": "number", "description": "Project ID (from list_projects)"},
				"limit":      map[string]any{"type": "number", "description": "Max commits to return (default 10, max 50)"},
			},
			"required": []string{"project_id"},
		},
		s.toolGetRecentCommits,
	)
	reg.Register(
		"get_heatmap",
		"Get daily code-change heatmap for one project over a trailing window of days. Returns per-day lines_added, lines_deleted and commits.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"project_id": map[string]any{"type": "number", "description": "Project ID (from list_projects)"},
				"days":       map[string]any{"type": "number", "description": "Number of trailing days (default 30, max 90)"},
			},
			"required": []string{"project_id"},
		},
		s.toolGetHeatmap,
	)
	reg.Register(
		"get_project_overview",
		"Get a project's overview: name, path, repository count, total and personal lines added/deleted for today, and whether today is below the daily standard.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"project_id": map[string]any{"type": "number", "description": "Project ID (from list_projects)"},
			},
			"required": []string{"project_id"},
		},
		s.toolGetProjectOverview,
	)
	reg.Register(
		"query_project_stats",
		"Query aggregate daily code-change stats for one or more projects. Required when the user has selected several projects from project list. Returns one record per project.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"project_ids": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "number"},
					"description": "Project IDs obtained from list_projects.",
				},
				"date": map[string]any{
					"type":        "string",
					"description": "Date in YYYY-MM-DD format.",
				},
			},
			"required": []string{"project_ids", "date"},
		},
		s.toolQueryProjectStats,
	)
}

func (s *Service) toolGetRecentCommits(ctx context.Context, args map[string]any) (any, error) {
	projectID := int64(0)
	if v, ok := args["project_id"].(float64); ok {
		projectID = int64(v)
	}
	limit := 10
	if v, ok := args["limit"].(float64); ok && v > 0 {
		if int(v) < limit {
			limit = int(v)
		}
		if limit > 50 {
			limit = 50
		}
	}
	if projectID == 0 {
		return nil, fmt.Errorf("project_id is required")
	}
	repos, err := db.GetRepositoriesByProjectID(s.db, projectID)
	if err != nil {
		return nil, err
	}
	if len(repos) == 0 {
		return []map[string]any{}, nil
	}
	var paths []string
	for _, r := range repos {
		paths = append(paths, r.Path)
	}
	commits, err := stats.GetRecentCommits(paths, "", limit)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(commits))
	for _, c := range commits {
		out = append(out, map[string]any{
			"hash":    c.Hash,
			"time":    c.Time,
			"message": c.Message,
			"author":  c.Author,
			"repo":    c.Repo,
			"branch":  c.Branch,
		})
	}
	return out, nil
}

func (s *Service) toolGetHeatmap(ctx context.Context, args map[string]any) (any, error) {
	projectID := int64(0)
	if v, ok := args["project_id"].(float64); ok {
		projectID = int64(v)
	}
	days := 30
	if v, ok := args["days"].(float64); ok && v > 0 {
		if int(v) < days {
			days = int(v)
		}
		if days > 90 {
			days = 90
		}
	}
	if projectID == 0 {
		return nil, fmt.Errorf("project_id is required")
	}
	today := stats.GetTodayDate()
	start := stats.DaysBefore(today, days-1)
	heatmap, err := db.GetHeatmapData(s.db, start, today, "", projectID)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(heatmap))
	for _, h := range heatmap {
		out = append(out, map[string]any{
			"date":          h.Date,
			"lines_added":   h.LinesAdded,
			"lines_deleted": h.LinesDeleted,
			"commits":       h.Commits,
		})
	}
	return out, nil
}

func (s *Service) toolGetProjectOverview(ctx context.Context, args map[string]any) (any, error) {
	projectID := int64(0)
	if v, ok := args["project_id"].(float64); ok {
		projectID = int64(v)
	}
	if projectID == 0 {
		return nil, fmt.Errorf("project_id is required")
	}
	project, err := db.GetProjectByID(s.db, projectID)
	if err != nil {
		return nil, err
	}
	repos, err := db.GetRepositoriesByProjectID(s.db, projectID)
	if err != nil {
		return nil, err
	}
	today := s.git.GetTodayDate()
	statsList, err := db.GetStatsByProject(s.db, projectID, today)
	if err != nil {
		return nil, err
	}
	var totalAdded, totalDeleted, myAdded, myDeleted int
	author := s.gitUser()
	for _, st := range statsList {
		totalAdded += st.LinesAdded
		totalDeleted += st.LinesDeleted
		if st.Author == author {
			myAdded += st.LinesAdded
			myDeleted += st.LinesDeleted
		}
	}
	codeStd := s.dailyCodeStandard()
	isWorkday := s.git.IsWorkday(today)
	belowStandard := isWorkday && myAdded < codeStd
	return map[string]any{
		"project_id":   projectID,
		"project_name": project.Name,
		"root_path":    project.RootPath,
		"repo_count":   len(repos),
		"date":         today,
		"total": map[string]any{
			"lines_added":   totalAdded,
			"lines_deleted": totalDeleted,
		},
		"mine": map[string]any{
			"lines_added":   myAdded,
			"lines_deleted": myDeleted,
		},
		"is_workday":     isWorkday,
		"below_standard": belowStandard,
		"daily_standard": codeStd,
	}, nil
}

// ---------------------------------------------------------------------------
// Streaming tool-calling loop (for AskAIWithEvidenceStream)
// ---------------------------------------------------------------------------

func (s *Service) toolQueryProjectStats(ctx context.Context, args map[string]any) (any, error) {
	projectIDsRaw, _ := args["project_ids"].([]any)
	date, _ := args["date"].(string)
	if len(projectIDsRaw) == 0 {
		return nil, fmt.Errorf("project_ids is required")
	}
	if date == "" {
		date = s.git.GetYesterdayDate()
	}
	if err := s.git.ValidateDate(date); err != nil {
		return nil, fmt.Errorf("invalid date %q: %w", date, err)
	}
	out := make([]any, 0, len(projectIDsRaw))
	for _, v := range projectIDsRaw {
		pid, ok := v.(float64)
		if !ok {
			return nil, fmt.Errorf("invalid project_id %v", v)
		}
		res, err := s.toolGetProjectStats(ctx, map[string]any{
			"project_id": pid,
			"date":       date,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, res)
	}
	return out, nil
}

// queryStatsBatchStat is the payload returned for one project when batch-querying
// project code-change stats from the dashboard.
type queryStatsBatchStat struct {
	ProjectID   int64  `json:"project_id"`
	ProjectName string `json:"project_name"`
	Date        string `json:"date"`
	Total       struct {
		LinesAdded   int `json:"lines_added"`
		LinesDeleted int `json:"lines_deleted"`
		FilesChanged int `json:"files_changed"`
	} `json:"total"`
	ByAuthor map[string]map[string]int `json:"by_author"`
	Repos    []map[string]any          `json:"repos"`
}

func (s *Service) QueryProjectStatsBatch(projectIDs []int64, date string) ([]queryStatsBatchStat, error) {
	if date == "" {
		date = s.git.GetYesterdayDate()
	}
	if err := s.git.ValidateDate(date); err != nil {
		return nil, fmt.Errorf("invalid date %q: %w", date, err)
	}
	out := make([]queryStatsBatchStat, 0, len(projectIDs))
	for _, pid := range projectIDs {
		statsList, err := db.GetStatsByProject(s.db, pid, date)
		if err != nil {
			return nil, err
		}
		repos, _ := db.GetRepositoriesByProjectID(s.db, pid)
		project, err := db.GetProjectByID(s.db, pid)
		if err != nil {
			return nil, err
		}

		var totalAdded, totalDeleted, totalFiles int
		byAuthor := make(map[string]map[string]int)
		for _, st := range statsList {
			totalAdded += st.LinesAdded
			totalDeleted += st.LinesDeleted
			totalFiles += st.FilesChanged
			if byAuthor[st.Author] == nil {
				byAuthor[st.Author] = map[string]int{}
			}
			byAuthor[st.Author]["lines_added"] += st.LinesAdded
			byAuthor[st.Author]["lines_deleted"] += st.LinesDeleted
			byAuthor[st.Author]["files_changed"] += st.FilesChanged
		}
		repoList := make([]map[string]any, 0, len(repos))
		for _, r := range repos {
			repoList = append(repoList, map[string]any{
				"repo_id": r.ID,
				"path":    r.Path,
				"name":    r.Path,
			})
		}
		out = append(out, queryStatsBatchStat{
			ProjectID:   pid,
			ProjectName: project.Name,
			Date:        date,
			Total: struct {
				LinesAdded   int `json:"lines_added"`
				LinesDeleted int `json:"lines_deleted"`
				FilesChanged int `json:"files_changed"`
			}{
				LinesAdded:   totalAdded,
				LinesDeleted: totalDeleted,
				FilesChanged: totalFiles,
			},
			ByAuthor: byAuthor,
			Repos:    repoList,
		})
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Source-code tools
// ---------------------------------------------------------------------------
//
// These tools let the AI conversation inspect ACTUAL source, not just the
// knowledge base. They are registered on the same service-internal registry
// that AskAI / AskAIWithEvidence feed the tool-calling loop, so they are
// invisible to the MCP repotory_* surface (no CoreVersion bump needed).
//
// A question like "why was the translation-document generation removed from
// createCbVirtualCustomer" cannot be answered from notes alone: the answer
// lives in the code. Without these tools the model only has search_notes, so
// it loops on empty knowledge-base hits until the round cap forces a
// text-only final round it still cannot answer - the failure the loop guards
// against.

// codeToolMaxMatches caps grep_code results so a broad pattern cannot dump
// the whole tree into the context window. The model re-narrows when hit.
const codeToolMaxMatches = 50

// codeToolMaxFileBytes caps read_source_file; a single huge file (minified
// JS, a generated lockfile) would otherwise eat the whole context budget.
const codeToolMaxFileBytes = 100 * 1024

// codeToolMaxLineBytes caps a single line: a minified source is one line, and
// returning 2 MB of it defeats the file cap. Lines longer than this are
// elided, so the model knows where to look without the payload ballooning.
// The cap covers the marker too (see elidedMark below).
const codeToolMaxLineBytes = 2048

// elidedMark ends a line that hit codeToolMaxLineBytes. It is ASCII only, so
// appending it cannot itself break a rune.
const elidedMark = " ...[elided]"

// truncateToRuneBoundary cuts s to at most max BYTES without splitting a
// multi-byte character: the cap is a byte budget (that is what a context
// window costs), but a cut in the middle of a rune would hand the model
// invalid UTF-8 - "中" is three bytes and 2048 is not a character boundary.
func truncateToRuneBoundary(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// codeToolMaxListings caps list_repo_files so a deep directory tree does not
// return thousands of entries in one result.
const codeToolMaxListings = 200

// codeToolIgnoredDirs are directory names that are never useful to read
// (build output, vendored deps, version control metadata). The walk skips
// them outright, which both keeps results relevant and protects the caps
// above from a 100k-file node_modules.
var codeToolIgnoredDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true,
	"node_modules": true, "vendor": true, "target": true, "build": true,
	"dist": true, "out": true, ".build": true, ".gradle": true, ".m2": true,
	"__pycache__": true, ".idea": true, ".vs": true, "coverage": true,
	".next": true, ".nuxt": true, ".cache": true,
}

// registerCodeTools adds the source-reading tools to the AI conversation's
// tool registry. A repo_path argument may name one Git repository OR a
// directory that contains repositories: it is resolved the same way the
// dashboard stats tools do (resolveStatsRepoPaths), so a question asked over
// a whole project root reaches every repository underneath it.
func (s *Service) registerCodeTools(reg *aitools.Registry) {
	reg.Register(
		"grep_code",
		"Search source-code TEXT across a repository, a directory of repositories, or a plain project directory (git or not). "+
			"CALL THIS when a question is about how CODE behaves, what a function does, "+
			"or where an identifier is defined/used - NOT about commit counts or knowledge notes. "+
			"Pattern is a plain substring (case-insensitive). Returns up to 50 matches as 'path:line: text'. "+
			"If it is truncated, narrow the pattern or add file_glob (e.g. '*.java').",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"repo_path": map[string]any{"type": "string", "description": "Absolute path to a git repository, a directory containing repositories, or any project directory: it is searched directly"},
				"pattern":   map[string]any{"type": "string", "description": "Substring to find in source files"},
				"file_glob": map[string]any{"type": "string", "description": "Optional glob limiting which files, e.g. '*.java' or '*.go'"},
			},
			"required": []string{"repo_path", "pattern"},
		},
		s.toolGrepCode,
	)
	reg.Register(
		"read_source_file",
		"Read the ACTUAL content of one source file from a repository. "+
			"CALL THIS after grep_code has located a symbol, to read the function body, a branch, or a comment that explains a decision. "+
			"Returns the file with line numbers. Use start_line / end_line (1-based) to read a slice of a large file. "+
			"The result is capped; if it is truncated, re-request the range you care about.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"repo_path":  map[string]any{"type": "string", "description": "Absolute path to the repository or project directory containing the file"},
				"file_path":  map[string]any{"type": "string", "description": "Path to the file, relative to the repo root or absolute within it"},
				"start_line": map[string]any{"type": "number", "description": "Optional 1-based first line to return"},
				"end_line":   map[string]any{"type": "number", "description": "Optional 1-based last line to return (inclusive)"},
			},
			"required": []string{"repo_path", "file_path"},
		},
		s.toolReadSourceFile,
	)
	reg.Register(
		"list_repo_files",
		"List the files under one directory inside a repository, to orient before reading or searching. "+
			"CALL THIS to find where in the tree a module or package lives. Skips build output, vendored deps and VCS metadata. "+
			"Returns up to 200 relative paths; pass dir to descend one level.",
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"repo_path": map[string]any{"type": "string", "description": "Absolute path to the repository or project directory"},
				"dir":       map[string]any{"type": "string", "description": "Subdirectory relative to the repo root (empty = repo root)"},
			},
			"required": []string{"repo_path"},
		},
		s.toolListRepoFiles,
	)
}

// repoRoots resolves a repo_path argument into the concrete repository roots
// to operate on, reusing the dashboard stats resolution so both tool families
// agree on what "a repository or a directory of repositories" means. When the
// path already is a single repo it stays single-root; otherwise every git
// repository beneath it is discovered.
//
// The stats resolution is git-bound because stats need commit history, but a
// Cinder-maintained project is not necessarily a git repository: imported
// sessions, plain notes folders, and a parent directory holding unrelated
// material are all tracked projects whose RootPath contains no .git at or
// under it. The code tools read files, not history, so when git resolution
// comes up empty but the path is an existing directory, the directory itself
// becomes the read root — "no git repository found" must not make every code
// tool fail on a real project (2026-12-15: the desktop ask on such a project
// could not read it at all and burned rounds re-deriving the tree).
func (s *Service) repoRoots(ctx context.Context, repoPath string) ([]string, error) {
	if repoPath == "" {
		return nil, fmt.Errorf("repo_path is required")
	}
	roots, err := resolveStatsRepoPaths(ctx, repoPath)
	if err == nil {
		return roots, nil
	}
	abs, absErr := filepath.Abs(repoPath)
	if absErr != nil {
		return nil, err
	}
	if info, statErr := os.Stat(abs); statErr == nil && info.IsDir() {
		return []string{abs}, nil
	}
	return nil, err
}

// resolveRootToRepo collapses a possibly-multi-root resolution back to the
// single root that a per-file tool needs. grep_code and list_repo_files work
// over all roots (they return per-file paths anyway); read_source_file needs
// exactly one repo root to anchor file_path against. When the argument named
// a single repository the resolution is single-rooted; a directory that
// expands to several repositories is an error for read_source_file, because
// "the file" is ambiguous across them.
func resolveRootToRepo(roots []string, repoPath string) (string, error) {
	switch len(roots) {
	case 0:
		return "", fmt.Errorf("no git repository found at or under %q", repoPath)
	case 1:
		return roots[0], nil
	default:
		return "", fmt.Errorf(
			"%q expands to %d repositories; read_source_file needs one - pass a specific repository path or add the repo name to file_path",
			repoPath, len(roots))
	}
}

// withinRoot reports whether abs is the root or sits under it. This is the
// directory-traversal guard: a file_path of ../../etc/passwd must never
// escape the repository it was anchored to.
func withinRoot(abs, root string) bool {
	if abs == root {
		return true
	}
	prefix := root + string(filepath.Separator)
	return strings.HasPrefix(abs, prefix)
}

// withinRootResolved is withinRoot plus a symlink resolution. The prefix test
// alone is lexical, so a symlink INSIDE the repository that points outside it
// (repo/link.txt -> ~/.ssh/id_rsa) passes the lexical check and hands the model
// a file the guard was supposed to refuse. Both sides are resolved before the
// comparison; a path that does not exist yet resolves to its longest existing
// ancestor, which is exactly what a "can this be read" check needs. When the
// root itself cannot be resolved the lexical result stands rather than denying
// every read.
func withinRootResolved(abs, root string) bool {
	if !withinRoot(abs, root) {
		return false
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return true
	}
	resolvedAbs, err := filepath.EvalSymlinks(abs)
	if err != nil {
		// abs does not exist (or cannot be resolved): the ReadFile call will
		// fail with its own, more specific error. Lexical containment already
		// held, so there is nothing more to refuse here.
		return true
	}
	return withinRoot(resolvedAbs, resolvedRoot)
}

func (s *Service) toolGrepCode(ctx context.Context, args map[string]any) (any, error) {
	repoPath, _ := args["repo_path"].(string)
	pattern, _ := args["pattern"].(string)
	fileGlob, _ := args["file_glob"].(string)
	pattern = strings.ToLower(pattern)
	if pattern == "" {
		return nil, fmt.Errorf("pattern is required")
	}

	roots, err := s.repoRoots(ctx, repoPath)
	if err != nil {
		return nil, err
	}

	var matches []string
	truncated := false
	for _, root := range roots {
		if truncated {
			break
		}
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				if os.IsPermission(err) {
					if d != nil && d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				return nil
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if d.IsDir() {
				name := d.Name()
				if name != filepath.Base(root) && codeToolIgnoredDirs[name] {
					return filepath.SkipDir
				}
				return nil
			}
			if fileGlob != "" {
				ok, gerr := filepath.Match(fileGlob, d.Name())
				if gerr != nil {
					return nil // a bad glob skips this file, not the whole walk
				}
				if !ok {
					return nil
				}
			}
			data, rerr := os.ReadFile(p)
			if rerr != nil {
				return nil
			}
			if len(data) > codeToolMaxFileBytes {
				return nil // a binary or oversized file is not a text match
			}
			rel, rerr := filepath.Rel(root, p)
			if rerr != nil {
				rel = p
			}
			// The tool promises 'path:line: text' to the model. On Windows
			// filepath.Rel returns backslashes, so the same question produced
			// a different-looking answer per platform (and a match string
			// the model then has to un-escape to use as a file_path). Emit
			// forward slashes everywhere, like list_repo_files does.
			prefix := filepath.ToSlash(rel) + ":"
			for i, line := range strings.Split(string(data), "\n") {
				if strings.Contains(strings.ToLower(line), pattern) {
					matches = append(matches, fmt.Sprintf("%s%d: %s", prefix, i+1, strings.TrimRight(line, "\r")))
					if len(matches) >= codeToolMaxMatches {
						truncated = true
						return filepath.SkipAll
					}
				}
			}
			return nil
		})
		if err != nil && err != filepath.SkipAll && ctx.Err() == nil {
			return nil, err
		}
	}

	return map[string]any{
		"repo_path": repoPath,
		"pattern":   pattern,
		"count":     len(matches),
		"truncated": truncated,
		"matches":   matches,
	}, nil
}

func (s *Service) toolReadSourceFile(ctx context.Context, args map[string]any) (any, error) {
	repoPath, _ := args["repo_path"].(string)
	filePath, _ := args["file_path"].(string)
	if filePath == "" {
		return nil, fmt.Errorf("file_path is required")
	}

	roots, err := s.repoRoots(ctx, repoPath)
	if err != nil {
		return nil, err
	}
	root, err := resolveRootToRepo(roots, repoPath)
	if err != nil {
		return nil, err
	}

	// Anchor file_path to the single repository root and refuse to escape it.
	abs := filePath
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, abs)
	}
	abs = filepath.Clean(abs)
	if !withinRootResolved(abs, root) {
		return nil, fmt.Errorf("file_path %q escapes the repository root %q", filePath, root)
	}

	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", filePath, err)
	}

	start := 1
	end := 0 // 0 means "to the end"
	if v, ok := toIntArg(args["start_line"]); ok && v > 0 {
		start = v
	}
	if v, ok := toIntArg(args["end_line"]); ok {
		end = v
	}

	lines := strings.Split(string(data), "\n")
	totalLines := len(lines)
	from := start
	to := totalLines
	if end > 0 {
		if end < totalLines {
			to = end
		}
	}
	if from < 1 {
		from = 1
	}
	if from > totalLines {
		from = totalLines
	}
	if to < from {
		to = from - 1 // empty range
	}

	// Build the numbered slice, eliding any single line that would blow the
	// context budget on its own.
	var buf strings.Builder
	elided := 0
	for i := from; i <= to; i++ {
		line := strings.TrimRight(lines[i-1], "\r")
		if len(line) > codeToolMaxLineBytes {
			// Keep the emitted line within the cap INCLUSIVE of the marker:
			// slicing to the cap and then appending it would return more than
			// the constant promises.
			line = truncateToRuneBoundary(line, codeToolMaxLineBytes-len(elidedMark)) + elidedMark
			elided++
		}
		fmt.Fprintf(&buf, "%5d\t%s\n", i, line)
	}

	rel, rerr := filepath.Rel(root, abs)
	if rerr != nil {
		rel = abs
	}
	// Same reason as grep_code: the model reads this back and may pass it as
	// file_path on the next call, so it must be the portable form.
	rel = filepath.ToSlash(rel)

	return map[string]any{
		"repo_path":    repoPath,
		"file":         rel,
		"total_lines":  totalLines,
		"start_line":   from,
		"end_line":     to,
		"elided_lines": elided,
		"content":      buf.String(),
	}, nil
}

func (s *Service) toolListRepoFiles(ctx context.Context, args map[string]any) (any, error) {
	repoPath, _ := args["repo_path"].(string)
	dir, _ := args["dir"].(string)

	roots, err := s.repoRoots(ctx, repoPath)
	if err != nil {
		return nil, err
	}

	var files []string
	truncated := false
	for _, root := range roots {
		if truncated {
			break
		}
		walkRoot := root
		if dir != "" {
			candidate := filepath.Join(root, dir)
			candidate = filepath.Clean(candidate)
			if !withinRoot(candidate, root) {
				return nil, fmt.Errorf("dir %q escapes the repository root %q", dir, root)
			}
			if _, statErr := os.Stat(candidate); statErr != nil {
				return nil, fmt.Errorf("dir %q not found in %s: %w", dir, root, statErr)
			}
			walkRoot = candidate
		}
		err := filepath.WalkDir(walkRoot, func(p string, d os.DirEntry, werr error) error {
			if werr != nil {
				if os.IsPermission(werr) {
					if d != nil && d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				return nil
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if d.IsDir() {
				name := d.Name()
				// The starting directory is kept; ignored subdirs are skipped.
				if p != walkRoot && codeToolIgnoredDirs[name] {
					return filepath.SkipDir
				}
				return nil
			}
			rel, rerr := filepath.Rel(root, p)
			if rerr != nil {
				rel = p
			}
			files = append(files, filepath.ToSlash(rel))
			if len(files) >= codeToolMaxListings {
				truncated = true
				return filepath.SkipAll
			}
			return nil
		})
		if err != nil && err != filepath.SkipAll && ctx.Err() == nil {
			return nil, err
		}
	}

	return map[string]any{
		"repo_path": repoPath,
		"count":     len(files),
		"truncated": truncated,
		"files":     files,
	}, nil
}

// toIntArg coerces a numeric tool argument (the JSON layer hands numbers as
// float64) into an int, mirroring how the dashboard tools read project_id.
func toIntArg(v any) (int, bool) {
	f, ok := v.(float64)
	if !ok {
		return 0, false
	}
	return int(f), true
}
