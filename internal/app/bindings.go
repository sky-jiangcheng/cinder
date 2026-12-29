package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"repotory/internal/aiclient"
	"strings"
	"time"

	"repotory/internal/bounds"
	pluginruntime "repotory/internal/core/plugin/runtime"
	"repotory/internal/db"
	"repotory/internal/domain"
	"repotory/internal/integrity"
	"repotory/internal/service"
	"repotory/internal/stats"
	"repotory/internal/writerapi"
)

// --- Wails binding ↔ MCP tool audit (P32, 2026-10-02) -----------------------
//
// Every binding below is intentional — either backed by a repotory_* MCP tool
// (the agent-facing surface) or a deliberate desktop-only GUI/admin affordance.
// No dead or duplicate bindings were found. Sections map to the groups below.
//
// MCP-backed (same capability is exposed to agents too):
//   GetProjects→projects_list, GetProjectStats→projects_stats,
//   GetProjectOverview→context, TriggerScan→scan,
//   ListNotes/ListAllNotes→notes_list, SearchNotes/SearchAll→notes_search,
//   CreateNote/CreateNoteWithMeta→notes_create,
//   UpdateNote/UpdateNoteFull/UpdateNoteMeta→notes_update,
//   BrowseWikiPages/SearchWikiPages→wiki_search, GetWikiPage→wiki_read.
//
// Desktop-only (no MCP equivalent by design — GUI state, admin, or file UX):
//   Projects: UpdateProjectLevel, ToggleStar, RefreshProjectHistory,
//             GetRepoCommits, GetProjectCommits
//   Organize (ADR-0023): ListOrganizeGroups, ReassignLandingNotes,
//             DeleteLandingProject — human curation of landing buckets; the
//             delete is a confirmed action, never an automatic cascade.
//   AI: AskAIWithEvidence, FileAnswerAsPage, StartAskStream (evidence-gated Q&A,
//       its query-loop filing, and the streaming variant; desktop UI consumers by
//       design — StartAskStream rides Wails events, so no MCP/HTTP twin)
//   Wiki: RunWikiLint (ADR-0014 W4 lint; read-only over pages, writes todos only)
//   Memory layers (ADR-0014 W5): LayeredProjectContext (orientation-first,
//             budget-bounded L3/L2/L1/L0 assembly; read-only)
//   Async jobs (ADR-0016): StartCompileJob, StartLintJob, GetCompileJob,
//             ListCompileJobs, CancelCompileJob — submission returns at once so a
//             multi-minute LLM batch never blocks a caller. One queue with two
//             kernels (待决 ①); ListCompileJobs filters by kind.
//   Progressive search (ADR-0077): StartSearchJob, GetSearchJob — the search
//             box's poll handle. Local hits come back with the submission, the
//             remote-embedding arm lands on a later poll. Agents use the
//             synchronous SearchAll / repotory_notes_search instead.
//   Wiki compile & review (ADR-0015): CompileNote, CompileProjectNotes,
//             ListPendingWikiPages, ApproveWikiPage, RejectWikiPage. Deliberately
//             no MCP twin: an agent able to write pending knowledge would bypass
//             the human gate the whole design rests on.
//   Workspace chrome: ResolveWorkspacePath — read-only path→project/repository
//             resolution so the IDE can show what it matched. No MCP twin by
//             design: agents pass `path` to repotory_context instead, and a second
//             client-side implementation of the matcher is the failure this avoids.
//   Knowledge graph (ADR-0019/0020/0021): FindMergeCandidates, MergeWikiPages,
//             SuggestWikiLinks, RunCommunitySummary, ListWikiPageVersions, DiffWikiPageVersion.
//             Also no MCP twin, for two different reasons worth keeping apart:
//             MergeWikiPages destroys knowledge and must only ever follow a human
//             decision, while RunCommunitySummary writes model output into the
//             library and would defeat the review queue if an agent could call it.
//             The three read-only structural ones (candidates, versions, diff) stay
//             unexported to agents for the same reason the review queue does — they
//             are the surfaces a person looks at to decide.
//   Scan: GetScanStatus (progress polling)
//   Dashboard: GetSummary, GetHeatmapData, GetStatusBar, GetTodoCounts, GetNoteCounts
//   Notes lifecycle: DeleteNote, PinNote, MoveNote, ListNoteVersions,
//                    RestoreNoteVersion, DiffNoteVersions
//   Todos: ListTodos, CreateTodo, ToggleTodo, DeleteTodo, ReorderTodos
//   Config: GetConfig, UpdateConfig, UpdateScanRoots
//   Exports: GenerateLLMsTxt, ExportNoteAsMarkdown, ExportMemoryJSON
//   Plugins/knowledge sources: GetKnowledgeSources, GetKnowledgeSyncStatus,
//                              TriggerKnowledgeImport, PreviewKnowledgeImport,
//                              TriggerAllKnowledgeImports, ImportClaudeMemory,
//                              CaptureClaudeHandoff
//   Memory ring (D25 first screen): ListRecentHandoffs — content-free
//                    entries; reading a handoff stays on the knowledge page
//   IDE chrome: LatestHandoff (timestamp/title only; content stays behind notes_read)
//
// Conversely these MCP tools have no binding (agent-only flows, served straight
// off the service layer): repotory_ask, repotory_handoff, repotory_agent_score,
// repotory_integrity, repotory_notes_read.

// --- Projects ---------------------------------------------------------------

// GetProjects returns enriched project summaries, optionally filtered by date
// and starred status.
func (a *App) GetProjects(date string, starredOnly bool) []service.ProjectResponse {
	return a.svc.GetProjects(date, starredOnly)
}

// GetProjectDetail returns a project with all its repositories and stats.
func (a *App) GetProjectDetail(id int64) (*service.ProjectDetailResponse, error) {
	return a.svc.GetProjectDetail(id)
}

// GetProjectStats returns daily stats for a project, optionally by date.
func (a *App) GetProjectStats(id int64, date string) []domain.DailyStat {
	return a.svc.GetProjectStats(id, date)
}

// QueryProjectStatsBatchResult is the per-project payload returned by
// QueryProjectStatsBatch.
type QueryProjectStatsBatchResult struct {
	ProjectID int64  `json:"project_id"`
	Project   string `json:"project"`
	Date      string `json:"date"`
	Total     struct {
		LinesAdded   int `json:"lines_added"`
		LinesDeleted int `json:"lines_deleted"`
		FilesChanged int `json:"files_changed"`
	} `json:"total"`
	ByAuthor map[string]map[string]int `json:"by_author"`
	Repos    []map[string]any          `json:"repos"`
}

// QueryProjectStatsBatch returns a per-project summary of daily code-change
// stats for the requested project ids. Used when the user selects several
// projects from the tool-calling project picker.
func (a *App) QueryProjectStatsBatch(projectIDs []int64, date string) ([]QueryProjectStatsBatchResult, error) {
	stats, err := a.svc.QueryProjectStatsBatch(projectIDs, date)
	if err != nil {
		return nil, err
	}
	out := make([]QueryProjectStatsBatchResult, 0, len(stats))
	for _, s := range stats {
		out = append(out, QueryProjectStatsBatchResult{
			ProjectID: s.ProjectID,
			Project:   s.ProjectName,
			Date:      s.Date,
			Total:     s.Total,
			ByAuthor:  s.ByAuthor,
			Repos:     s.Repos,
		})
	}
	return out, nil
}

// GetRepoCommits returns one repository's commit log, newest first. Backs the
// repo row's commit list: the stored daily_stats rows carry no message or SHA,
// so the list is read from git on demand and works without a forge remote.
func (a *App) GetRepoCommits(repoID int64, limit int) ([]stats.RecentCommit, error) {
	return a.svc.GetRepoCommits(repoID, limit)
}

// GetProjectCommits returns the merged cross-repo commit log for a project,
// newest first. Backs the commits tab's unified timeline.
func (a *App) GetProjectCommits(projectID int64, limit int) ([]stats.RecentCommit, error) {
	return a.svc.GetProjectCommits(projectID, limit)
}

// SearchCommits backs the searchable, paginated commit log on the project page.
// repoID=0 means the whole project; any other value narrows to one repository.
func (a *App) SearchCommits(projectID, repoID int64, query string, offset, limit int) (*service.CommitPage, error) {
	return a.svc.SearchCommits(projectID, repoID, query, offset, limit)
}

// GetCommitDiff returns one commit's patch split by file for the two-pane view.
func (a *App) GetCommitDiff(repoID int64, sha string) (*service.CommitDiff, error) {
	return a.svc.GetCommitDiff(repoID, sha)
}

// GetCommitFile reads one side of a file's before/after comparison.
func (a *App) GetCommitFile(repoID int64, sha, filePath string, before bool) (*service.FileSnapshot, error) {
	return a.svc.GetCommitFile(repoID, sha, filePath, before)
}

// PreviewProjectMergeUp is the read-only half of the destructive "merge up" action:
// it reports which sibling projects would be absorbed and deleted, with their
// repository/note/todo counts. The UI shows this before it is allowed to ask for
// confirmation.
func (a *App) PreviewProjectMergeUp(id int64) (*service.MergePreview, error) {
	return a.svc.PreviewProjectMergeUp(id)
}

// UpdateProjectLevel adjusts the grouping level. `confirmed` must be true for
// direction "up", which absorbs and deletes sibling projects along with their notes
// and todos; the service refuses otherwise. "down" splits by repository (it is not an
// undo of a merge) and ignores the flag.
func (a *App) UpdateProjectLevel(id int64, direction string, confirmed bool) (*service.LevelUpdateResult, error) {
	return a.svc.UpdateProjectLevel(id, direction, confirmed)
}

// ToggleStar flips the starred status of a project.
func (a *App) ToggleStar(projectID int64) (bool, error) { return a.svc.ToggleStar(projectID) }

// --- Organize (ADR-0023) ----------------------------------------------------
// Desktop-only: these back the knowledge-base "organize" surface that lands
// unfiled notes (import placeholders / the default bucket) onto real projects.
// Deliberately no MCP twin — organizing is a human curation act, and Delete-
// LandingProject is the user-confirmed "delete this placeholder and its notes".

// ListOrganizeGroups returns the landing projects (placeholders / default) that
// still hold notes, for the organize view.
func (a *App) ListOrganizeGroups() []domain.OrganizeGroup { return a.svc.ListOrganizeGroups() }

// ReassignLandingNotes moves every note from a landing project to a target real
// (or default) project and returns the count moved.
func (a *App) ReassignLandingNotes(sourceID, targetID int64) (int, error) {
	return a.svc.ReassignLandingNotes(sourceID, targetID)
}

// DeleteLandingProject removes an import-placeholder project; deleteNotes confirms
// removing the notes still in it. The default and scanned projects are rejected.
func (a *App) DeleteLandingProject(id int64, deleteNotes bool) error {
	return a.svc.DeleteLandingProject(id, deleteNotes)
}

// RefreshProjectHistory triggers a full 365-day stats backfill for a single
// project's repositories.
func (a *App) RefreshProjectHistory(projectID int64) (map[string]any, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if err := a.svc.RefreshProjectHistory(ctx, projectID); err != nil {
		return nil, err
	}
	return map[string]any{"success": true}, nil
}

// SearchProjects searches for projects by name or path.
func (a *App) SearchProjects(query string) []service.ProjectResponse {
	return a.svc.SearchProjects(query)
}

// GetProjectOverview returns mined knowledge for a project detail page.
func (a *App) GetProjectOverview(projectID int64) (*service.ProjectOverview, error) {
	return a.svc.GetProjectOverview(projectID)
}

// --- Scan -------------------------------------------------------------------

// TriggerScan starts an async full repository scan and returns immediately.
func (a *App) TriggerScan() (*service.ScanResult, error) {
	// Write-classified (bindingWrites): under the single-writer contract a
	// client-role process forwards to the elected writer (ADR-0058). The
	// catalogue's scan.run is the synchronous twin of this binding's async
	// scan, so the forwarded form returns the finished result instead of a
	// progress handle — same data, one call, and GetScanStatus stays meaningful
	// for the local path.
	if a.writers != nil && a.writers.DecideWrite("TriggerScan") == writerapi.WriteForward {
		var res service.ScanResult
		if err := a.writers.ExecuteInto(a.context(), writerapi.MethodScanRun, struct{}{}, &res); err != nil {
			return nil, err
		}
		return &res, nil
	}
	return a.svc.TriggerScan()
}

// GetScanStatus returns the current scan progress.
func (a *App) GetScanStatus() *service.ScanStatus { return a.svc.GetScanStatus() }

// --- Summary / heatmap / status ----------------------------------------------

// GetSummary returns aggregated stats for a given date; starredOnly restricts
// the aggregation to starred projects' repositories so the dashboard header
// matches the filtered list's scope.
func (a *App) GetSummary(date string, starredOnly bool) (*service.SummaryData, error) {
	return a.svc.GetSummary(date, starredOnly)
}

// GetHeatmapData returns daily commit stats for the past year. A positive
// projectID restricts the aggregation to that project's repositories.
func (a *App) GetHeatmapData(projectID int64) *service.HeatmapResponse {
	return a.svc.GetHeatmapData(projectID)
}

// GetStatusBar returns current status bar information (30s cached).
func (a *App) GetStatusBar() *service.StatusBarData { return a.svc.GetStatusBar() }

// GetTodoCounts returns incomplete and total todo counts per project.
func (a *App) GetTodoCounts() []domain.TodoCount { return a.svc.GetTodoCounts() }

// GetNoteCounts returns the count of notes per project.
func (a *App) GetNoteCounts() []domain.NoteCount { return a.svc.GetNoteCounts() }

// --- Search -----------------------------------------------------------------

// SearchNotes searches note content/title/tags across all projects.
func (a *App) SearchNotes(query string) ([]domain.SearchHit, error) {
	return a.svc.SearchNotes(context.Background(), query)
}

// SearchAll searches notes and todos together.
func (a *App) SearchAll(query string) ([]domain.SearchHit, error) {
	return a.svc.SearchAll(context.Background(), query)
}

// StartSearchJob starts a progressive search and returns with the local hits
// already in hand (ADR-0077).
//
// SearchAll is one complete answer and stays the agent/CLI path. The UI cannot
// use it: the semantic arm's query embedding is a remote round trip of 4–12s,
// and a search box that shows nothing for that long reads as broken. This
// binding splits the wait — local hits now, refined hits via GetSearchJob.
func (a *App) StartSearchJob(query string) (*service.SearchJob, error) {
	return a.svc.StartSearchJob(a.context(), query)
}

// GetSearchJob reports a progressive search's state (ADR-0077). Polled by the
// UI until State is "done".
func (a *App) GetSearchJob(id string) (*service.SearchJob, error) {
	return a.svc.GetSearchJob(id)
}

// --- Notes ------------------------------------------------------------------

// ListNotes returns all notes for a project.
func (a *App) ListNotes(projectID int64) []domain.Note { return a.svc.ListNotes(projectID) }

// GetNote returns one note by ID, with its full body.
//
// Exists for the IDE plugins' knowledge reader: a search hit carries only
// the matched excerpt, and expanding it in place needs the note itself.
// The MCP twin (repotory_notes_read) already reads the same service
// method, so this is a surface, not new logic.
func (a *App) GetNote(noteID int64) (*domain.Note, error) { return a.svc.GetNote(noteID) }

// OrganizeNote asks the configured AI to restructure one note and returns the
// PROPOSAL — nothing is written. The human gate of the review design
// (ADR-0015) holds for machine-generated content: the caller puts the result
// into the note editor, the person edits, and only their save (UpdateNoteFull)
// lands it. The MCP twin is repotory_notes_organize.
func (a *App) OrganizeNote(noteID int64) (*service.NoteOrganizeResult, error) {
	return a.svc.OrganizeNote(noteID)
}

// NoteInsights returns the AI layer of every note in scope: cached card
// summary, keywords, and up to three related notes with the terms that link
// them. Reads only — the summary cache is read here, never written — so a card
// grid can call it on page load. projectID <= 0 means the whole knowledge base.
func (a *App) NoteInsights(projectID int64) []domain.NoteInsight {
	return a.svc.NoteInsights(projectID)
}

// GenerateNoteInsights summarizes a batch of notes and caches the result. An
// empty noteIDs fills the gaps (notes whose summary is missing or stale).
//
// Writes only the derived note_insights cache — the notes themselves are
// untouched — which is why this is not behind the human gate, but it IS
// write-classified: the cache lives in the same SQLite file as the knowledge
// base, and a non-writer process must not write it behind the writer's back.
func (a *App) GenerateNoteInsights(projectID int64, noteIDs []int64) (*domain.NoteInsightGeneration, error) {
	return a.svc.GenerateNoteInsights(projectID, noteIDs)
}

// DuplicateNotes returns suspected duplicate note pairs in scope, each with the
// terms the two notes share. Deterministic and model-free; a pair is a
// suggestion to look at, never an automatic merge.
func (a *App) DuplicateNotes(projectID int64) []domain.NoteDuplicate {
	return a.svc.DuplicateNotes(projectID)
}

// GenerateWeeklyReport drafts a weekly report from one week of a project's
// material and returns the PROPOSAL — nothing is written, exactly like
// OrganizeNote. weekOffset 0 is this week, -1 the previous one; a future week
// is refused because there is nothing in it to report.
//
// Desktop-only on purpose: an agent asked for a weekly report can read the
// same notes and commits itself, and would otherwise be handed a second,
// competing draft of the same week.
func (a *App) GenerateWeeklyReport(projectID int64, weekOffset int) (*service.NoteOrganizeResult, error) {
	return a.svc.GenerateWeeklyReport(a.ctx, projectID, weekOffset)
}

// CreateNote creates a new note for a project.
func (a *App) CreateNote(projectID int64, content string) (*domain.Note, error) {
	// Write-classified: client-role forwards via the catalogue (ADR-0058).
	if a.writers != nil && a.writers.DecideWrite("CreateNote") == writerapi.WriteForward {
		var note domain.Note
		// The binding's contract is CreateNote (no kind); the executor's
		// CreateNoteWithMeta with an empty kind lands as "knowledge", which is
		// what CreateNote stores.
		if err := a.writers.ExecuteInto(a.context(), writerapi.MethodNotesCreate, writerapi.NotesCreateArgs{
			ProjectID: projectID, Content: content, Kind: "log", Source: "desktop",
		}, &note); err != nil {
			return nil, err
		}
		return &note, nil
	}
	return a.svc.CreateNote(projectID, content)
}

// CreateNoteWithMeta creates a note with explicit title, tags, kind and source.
func (a *App) CreateNoteWithMeta(projectID int64, title, content, tags, kind, source string) (*domain.Note, error) {
	if a.writers != nil && a.writers.DecideWrite("CreateNoteWithMeta") == writerapi.WriteForward {
		var note domain.Note
		if err := a.writers.ExecuteInto(a.context(), writerapi.MethodNotesCreate, writerapi.NotesCreateArgs{
			ProjectID: projectID, Title: title, Content: content, Tags: tags, Kind: kind, Source: source,
		}, &note); err != nil {
			return nil, err
		}
		return &note, nil
	}
	return a.svc.CreateNoteWithMeta(projectID, title, content, tags, kind, source)
}

// UpdateNote updates the content of a note.
func (a *App) UpdateNote(noteID int64, content string) error {
	if a.writers != nil && a.writers.DecideWrite("UpdateNote") == writerapi.WriteForward {
		// UpdateNote keeps its stored metadata: read here (the read path is
		// not gated), then one catalogue update with the merged values — the
		// same merge the MCP tool does, one write path.
		note, err := a.svc.GetNote(noteID)
		if err != nil {
			return err
		}
		return a.writers.ExecuteInto(a.context(), writerapi.MethodNotesUpdate, writerapi.NotesUpdateArgs{
			NoteID: noteID, Content: content, Title: note.Title, Tags: note.Tags,
			Kind: note.Kind, Pinned: note.Pinned, ExpectedVersion: 0,
		}, nil)
	}
	return a.svc.UpdateNote(noteID, content)
}

// UpdateNoteFull updates both content and metadata in a single transaction.
//
// expectedVersion is the version the editor read when it opened the note
// (ADR-0057 D2); the write is refused with a conflict if another writer has
// moved past it. 0 means "no check" and is only for callers with no copy to be
// stale — the desktop editor always passes the real number, because it is the
// surface where a human is looking at one version while an agent rewrites it.
func (a *App) UpdateNoteFull(noteID int64, content, title, tags, kind string, pinned bool, expectedVersion int) error {
	if a.writers != nil && a.writers.DecideWrite("UpdateNoteFull") == writerapi.WriteForward {
		// expectedVersion rides along: the editor's optimistic lock (ADR-0057
		// D2) must survive the hop, and the executor passes it to the same
		// UpdateNoteFull the writer runs locally.
		return a.writers.ExecuteInto(a.context(), writerapi.MethodNotesUpdate, writerapi.NotesUpdateArgs{
			NoteID: noteID, Content: content, Title: title, Tags: tags,
			Kind: kind, Pinned: pinned, ExpectedVersion: expectedVersion,
		}, nil)
	}
	return a.svc.UpdateNoteFull(noteID, content, title, tags, kind, pinned, expectedVersion)
}

// DeleteNote removes a note.
func (a *App) DeleteNote(noteID int64) error { return a.svc.DeleteNote(noteID) }

// UpdateNoteMeta updates a note's editable metadata.
func (a *App) UpdateNoteMeta(noteID int64, title, tags, kind string, pinned bool) error {
	if a.writers != nil && a.writers.DecideWrite("UpdateNoteMeta") == writerapi.WriteForward {
		// Metadata-only: read for the current content (the executor's catalogue
		// method is whole-row UpdateNoteFull) and write the row back unchanged
		// in content. The extra read is the client's own handle; the WRITE still
		// has exactly one path.
		note, err := a.svc.GetNote(noteID)
		if err != nil {
			return err
		}
		return a.writers.ExecuteInto(a.context(), writerapi.MethodNotesUpdate, writerapi.NotesUpdateArgs{
			NoteID: noteID, Content: note.Content, Title: title, Tags: tags,
			Kind: kind, Pinned: pinned, ExpectedVersion: 0,
		}, nil)
	}
	return a.svc.UpdateNoteMeta(noteID, title, tags, kind, pinned)
}

// PinNote sets or clears the pinned flag on a note.
func (a *App) PinNote(noteID int64, pinned bool) error { return a.svc.PinNote(noteID, pinned) }

// MoveNote reassigns a note to a different project.
func (a *App) MoveNote(noteID, projectID int64) error { return a.svc.MoveNote(noteID, projectID) }

// ListTopics returns a project's topics with their note counts.
//
// The topic layer sits between a project and its notes (schema v27): a
// project holds topics, a note is filed under one of them.
func (a *App) ListTopics(projectID int64) []domain.NoteTopic {
	return a.svc.ListTopics(projectID)
}

// CreateTopic creates a topic in a project.
func (a *App) CreateTopic(projectID int64, name, description string) (*domain.NoteTopic, error) {
	return a.svc.CreateTopic(projectID, name, description)
}

// UpdateTopic renames a topic and/or changes its description.
func (a *App) UpdateTopic(topicID int64, name, description string) error {
	return a.svc.UpdateTopic(topicID, name, description)
}

// DeleteTopic removes a topic. The notes filed under it are kept and fall
// back to "no topic" — deleting a filing label must never destroy
// knowledge.
func (a *App) DeleteTopic(topicID int64) error { return a.svc.DeleteTopic(topicID) }

// SetNoteTopic files a note under a topic, or clears its topic when topicID
// is zero.
func (a *App) SetNoteTopic(noteID, topicID int64) error {
	return a.svc.SetNoteTopic(noteID, topicID)
}

// ListAllNotes returns every note across all projects with project info.
func (a *App) ListAllNotes() []domain.NoteWithProject { return a.svc.ListAllNotes() }

// ListAllTags returns the distinct set of tags used across all notes.
func (a *App) ListAllTags() []string { return a.svc.ListAllTags() }

// ListNoteVersions returns the recent version history for a note.
func (a *App) ListNoteVersions(noteID int64) []domain.NoteVersion {
	return a.svc.ListNoteVersions(noteID)
}

// RestoreNoteVersion restores a note to the content of a previous version.
func (a *App) RestoreNoteVersion(noteID, versionID int64) error {
	return a.svc.RestoreNoteVersion(noteID, versionID)
}

// DiffNoteVersions returns a line-based diff between a version and the note.
func (a *App) DiffNoteVersions(noteID, versionID int64) (string, error) {
	return a.svc.DiffNoteVersions(noteID, versionID)
}

// --- Todos ------------------------------------------------------------------

// ListTodos returns all todo items for a project.
func (a *App) ListTodos(projectID int64) []domain.Todo { return a.svc.ListTodos(projectID) }

// CreateTodo creates a new todo for a project.
func (a *App) CreateTodo(projectID int64, title string) (*domain.Todo, error) {
	return a.svc.CreateTodo(projectID, title)
}

// ToggleTodo flips the completed status of a todo.
func (a *App) ToggleTodo(todoID int64) error { return a.svc.ToggleTodo(todoID) }

// DeleteTodo removes a todo.
func (a *App) DeleteTodo(todoID int64) error { return a.svc.DeleteTodo(todoID) }

// ReorderTodos updates the sort_order for a list of todo IDs.
func (a *App) ReorderTodos(todoIDs []int64) error { return a.svc.ReorderTodos(todoIDs) }

// --- Config -----------------------------------------------------------------

// GetConfig returns all configuration settings and scan roots.
func (a *App) GetConfig() (*service.ConfigData, error) { return a.svc.GetConfig() }

// UpdateConfig sets a single configuration key-value pair.
func (a *App) UpdateConfig(key, value string) error { return a.svc.UpdateConfig(key, value) }

// UpdateScanRoots replaces the entire scan root list atomically.
//
// The submitted list is normalised first (see service.normalizeScanRoots): only
// real directories are stored, in canonical form, deduplicated. Entries that
// could not be accepted are reported in the result rather than failing the call,
// so a caller keeps the roots it asked for and learns which ones were dropped.
func (a *App) UpdateScanRoots(scanRoots []string) (*service.ScanRootsResult, error) {
	return a.svc.UpdateScanRoots(scanRoots)
}

// --- AI-facing exports --------------------------------------------------------

// GenerateLLMsTxt returns an aggregated Markdown document for AI consumption.
func (a *App) GenerateLLMsTxt() string { return a.svc.GenerateLLMsTxt() }

// ExportNoteAsMarkdown returns a single note as Markdown with YAML frontmatter.
func (a *App) ExportNoteAsMarkdown(noteID int64) string { return a.svc.ExportNoteAsMarkdown(noteID) }

// ExportMemoryJSON returns the knowledge base as an OMP-style portable memory
// JSON array (ADR-0013 interop seam; provisional, OMP is pre-v1). limit<=0 = all.
func (a *App) ExportMemoryJSON(limit int64) string { return a.svc.ExportMemoryJSON(int(limit)) }

// ExportMemoryPack returns a schema-versioned, checksummed JSON pack of the
// knowledge layer (notes, wiki pages, links, versions, project provenance).
// Derived indexes are rebuilt locally, so they are deliberately not carried.
func (a *App) ExportMemoryPack() (string, error) { return a.svc.ExportMemoryPack() }

// ImportMemoryPack loads a pack into one existing project. Content hashes and
// page slugs make a repeat import a no-op; links and versions follow remapped
// ids. An explicit human target is required — no agent may pick it.
func (a *App) ImportMemoryPack(projectID int64, payload string) (*service.ImportResult, error) {
	return a.svc.ImportMemoryPack(projectID, payload)
}

// RunBackupNow produces today's local database snapshot immediately (VACUUM
// INTO, ADR-0025 L1) and rotates old ones. The hourly ticker calls the same
// path; this binding exists for a settings-page button and scripted runs.
func (a *App) RunBackupNow() (string, error) { return a.svc.RunBackupNow() }

// CheckBackupCopyTarget inspects a candidate off-disk backup directory
// (ADR-0025 L3) and reports whether a copy could land there.
//
// The point of the binding is the one question a path cannot answer by
// looking at it: is the directory really on ANOTHER disk? A backup next to
// the database looks exactly like a backup on an external drive, and it is
// not one — the disk fails and both copies go with it.
//
// An empty path means "the target that is configured right now", so the
// settings page can show the state of what it already knows about.
//
// The report carries a machine-readable code, not a sentence: the UI renders
// it in the user's language.
func (a *App) CheckBackupCopyTarget(path string) (service.BackupCopyTargetReport, error) {
	return a.svc.CheckBackupCopyTarget(path)
}

// --- AI client wiring ----------------------------------------------------------

// ListAgentClients returns the AI clients this build can register the MCP
// server with (claude, cursor, vscode, windsurf).
//
// The UI asks instead of hardcoding the list: a client the backend cannot
// register must not be offered as a checkbox, and a client the backend gains
// later must appear without a frontend release.
func (a *App) ListAgentClients() []string { return service.AgentClientNames() }

// SetupAgentClients registers Cinder's MCP server with the AI clients the
// user picked, for one project, and optionally installs the Claude Code
// SessionEnd hook that writes the handoff note when a session ends and writes
// the managed repotory_* instruction block into the project's AGENTS.md /
// CLAUDE.md (ADR-0043 — the protocol-neutral half: the hook exists only for
// Claude Code, while every agent that reads an instruction file gets both
// sentences). enableCapture is the explicit claude_session_capture opt-in
// (ADR-0010): installing the hook alone leaves the gate off, which makes the
// hook's zero-credit primary path inert — the checkbox and the hook are one
// decision in the UI, and the report states the resulting gate.
//
// This is the desktop twin of the CLI's `repotory-init`: same files, same
// bytes (the two are pinned to one golden fixture by
// scripts/check-agent-init-contract.mjs).
//
// The report carries a machine-readable code, not a sentence: the UI renders
// it in the user's language. A refusal — a container project, a missing
// directory, a client that does not exist — is a code, not an error.
func (a *App) SetupAgentClients(projectID int64, clients []string, withHook, withInstructions, enableCapture bool) (service.AgentSetupReport, error) {
	return a.svc.SetupAgentClients(projectID, clients, withHook, withInstructions, enableCapture)
}

// AgentInstructionsStatusFor reports whether one project's directory carries
// the managed repotory block in AGENTS.md/CLAUDE.md ("ok"), has the files
// without the block ("no_block"), has neither ("missing"), or is a container
// where the question does not apply ("skipped"). It backs the collected-project
// checklist banner on the project page.
func (a *App) AgentInstructionsStatusFor(projectID int64) (*service.AgentInstructionsStatus, error) {
	return a.svc.AgentInstructionsStatusFor(projectID)
}

// MissingAgentInstructionsCount returns how many collected projects lack the
// managed block, for the dashboard badge. A missing block is the condition
// that left the handoff protocol idle for two weeks (see the 2026-11-10 audit
// recorded in the checklist's service comments), so the badge recomputes live
// instead of trusting a stored verdict.
func (a *App) MissingAgentInstructionsCount() int { return a.svc.MissingAgentInstructionsCount() }

// InstallAgentInstructions tops up ONE project's AGENTS.md/CLAUDE.md with the
// managed block and nothing else: no client configs, no hook, no dependency on
// the MCP binary. It is the checklist banner's one-click action — the user
// clicks it in the desktop app, which keeps "writing into the user's tracked
// instruction files" a decision a person makes, never a background side
// effect. Refusals come back as the same codes SetupAgentClients uses.
func (a *App) InstallAgentInstructions(projectID int64) (service.AgentSetupReport, error) {
	return a.svc.InstallAgentInstructions(projectID)
}

// RefreshAllAgentInstructions tops up the managed block in every collected
// project at once — the desktop twin of `cinder-capture refresh-agents`. It is
// the explicit catch-all for a store the desktop never opened or a block
// frozen by an older release, and ignores agent_instructions_auto (running it
// IS the intent). The report counts each outcome so the UI can show exactly
// what happened; one read-only file is counted as failed, not made fatal.
func (a *App) RefreshAllAgentInstructions() service.AgentInstructionsRefreshReport {
	return a.svc.RefreshAllAgentInstructions()
}

// --- Plugins / knowledge sources ----------------------------------------------

// GetKnowledgeSources returns registered knowledge importers with their state.
func (a *App) GetKnowledgeSources() []pluginruntime.SourceStatus { return a.svc.GetKnowledgeSources() }

// GetKnowledgeSyncStatus returns the periodic knowledge sync's last round
// (when it ran and whether any source in that round failed), for the plugins
// settings tab's sync status row.
func (a *App) GetKnowledgeSyncStatus() service.KnowledgeSyncStatus {
	return a.svc.KnowledgeSyncStatus()
}

// TriggerKnowledgeImport runs one knowledge source and returns its statistics.
func (a *App) TriggerKnowledgeImport(name string) (pluginruntime.ImportRun, error) {
	return a.svc.TriggerKnowledgeImport(name)
}

// PreviewKnowledgeImport runs one knowledge source in read-only preview mode
// and reports what it WOULD import, writing nothing (ADR-0011 决策 4 dry-run).
func (a *App) PreviewKnowledgeImport(name string) (pluginruntime.ImportPreview, error) {
	return a.svc.PreviewKnowledgeImport(name)
}

// TriggerAllKnowledgeImports runs every registered knowledge source.
func (a *App) TriggerAllKnowledgeImports() []pluginruntime.SourceRun {
	return a.svc.TriggerAllKnowledgeImports()
}

// ImportClaudeMemory imports notes from Claude's memory directories.
func (a *App) ImportClaudeMemory() (*service.ImportResult, error) {
	return a.svc.ImportClaudeMemory()
}

// CreateHandoff writes a structured session handoff from the desktop UI.
//
// It is the zero-config half of the session protocol (ADR-0007): the same
// record the agent path writes via repotory_handoff, entered by a person.
// The trial path matters because the agent path needs an MCP client, a model
// and a client that remembers to call the tool — three things a person
// evaluating the product on day one does not have.
//
// Each section is one bullet per line; blank lines are dropped by the
// service. Summary is required, and so is at least one of the four sections
// (the same contract the MCP tool enforces).
func (a *App) CreateHandoff(projectID int64, summary string, changes, decisions, gotchas, nextSteps []string) (*service.HandoffResult, error) {
	if a.writers != nil && a.writers.DecideWrite("CreateHandoff") == writerapi.WriteForward {
		// Source stays "desktop": the composer IS the desktop composer, even
		// when the write executes on the elected writer — provenance records
		// who wrote, not which process inserted the row.
		var res service.HandoffResult
		if err := a.writers.ExecuteInto(a.context(), writerapi.MethodHandoffCreate, writerapi.HandoffCreateArgs{
			ProjectID: projectID, Summary: summary, Changes: changes,
			Decisions: decisions, Gotchas: gotchas, NextSteps: nextSteps,
			Source: "desktop",
		}, &res); err != nil {
			return nil, err
		}
		return &res, nil
	}
	return a.svc.CreateHandoffNote(service.HandoffInput{
		ProjectID: projectID,
		Summary:   summary,
		Changes:   changes,
		Decisions: decisions,
		Gotchas:   gotchas,
		NextSteps: nextSteps,
		Source:    "desktop",
	})
}

// ListRecentHandoffs returns the first-screen memory ring's recent handoffs
// (content-free entries, newest first; D25). Desktop-only: the ring is the
// human entry point, agents read via repotory_notes_read / repotory_context.
func (a *App) ListRecentHandoffs(limit int) []service.HandoffEntry {
	return a.svc.ListRecentHandoffs(limit)
}

// ListHandoffTimeline returns the knowledge page's handoff timeline cards
// (newest first, with a body excerpt — a reader view, unlike the ring).
// Desktop-only like the ring: agents have repotory_notes_list / notes_read
// and need no second read surface of the same rows.
func (a *App) ListHandoffTimeline(limit int) []service.HandoffTimelineEntry {
	return a.svc.ListHandoffTimeline(limit)
}

// ListSessionLogTimeline returns the knowledge page's session-log timeline
// cards (newest first, with a cleaned excerpt). Same shape and same
// desktop-only rationale as ListHandoffTimeline: the log rows are already
// reachable by agents through notes_list / notes_read; this is UI chrome.
func (a *App) ListSessionLogTimeline(limit int) []service.SessionLogTimelineEntry {
	return a.svc.ListSessionLogTimeline(limit)
}

// CaptureClaudeHandoff runs an on-demand M1 session capture for one project
// (gated by the `claude_session_capture` config, default off). Desktop-only:
// agents push handoffs via repotory_handoff instead.
func (a *App) CaptureClaudeHandoff(projectID int64) (*service.HandoffResult, error) {
	return a.svc.CaptureClaudeHandoff(projectID)
}

// LatestHandoff returns a minimal status record for the most recent handoff
// (projectID>0 scopes it; 0 is global). It intentionally has no MCP twin: the
// body is available through notes_read, this binding is UI chrome only.
func (a *App) LatestHandoff(projectID int64) (*service.HandoffStatus, error) {
	return a.svc.LatestHandoff(projectID)
}

// RebuildEmbeddings (re)embeds every note into the semantic-search vector index.
// Desktop-only admin action; requires semantic_search enabled + a configured
// embedding endpoint (both default off — ADR-0012).
func (a *App) RebuildEmbeddings() (int, error) {
	return a.svc.RebuildEmbeddings()
}

// RebuildPageEmbeddings (re)embeds every APPROVED wiki page into the page vector
// index (ADR-0018 lane 2, schema v23). Desktop-only admin twin of
// RebuildEmbeddings: same semantic_search + endpoint gate, but it fills the
// separate page_embeddings index so graph-aware evidence can recall compiled
// pages. Kept as its own action because pages and notes embed in different index
// spaces and a user who only wants pages should not re-pay for every note.
func (a *App) RebuildPageEmbeddings() (int, error) {
	return a.svc.RebuildPageEmbeddings()
}

// AskAI forwards the question (with generated project context for projectID>0)
// to the OpenAI-compatible chat endpoint configured in Settings → AI, and
// returns the assistant reply for the Q&A panel.
func (a *App) AskAI(projectID int64, question string) (string, error) {
	return a.svc.AskAI(context.Background(), projectID, question)
}

// AskAIWithEvidence answers with a retrieved, citable context and returns the
// evidence it used, so the panel can render refs and offer 存为页面. AskAI stays
// as the plain path (and as the no-evidence fallback inside this one).
func (a *App) AskAIWithEvidence(projectID int64, question string) (*service.EvidenceAnswer, error) {
	return a.svc.AskAIWithEvidence(context.Background(), projectID, question, service.DefaultEvidenceBudget, nil, "")
}

// GetReviewConfig returns the daily-review settings (ADR-0053 D5).
//
// It is a desktop surface on purpose: it reports whether the job that reads
// the user's source code is armed, which is a fact the person in front of the
// app needs, not something an agent should be able to poll.
func (a *App) GetReviewConfig() (*service.ReviewConfig, error) {
	return a.svc.GetReviewConfig()
}

// UpdateReviewConfig persists the daily-review settings. Turning this on is a
// human decision — the job reads source and (with AI on) sends excerpts to a
// configured endpoint — so it is desktop-only for the same reason the other
// privacy gates are.
func (a *App) UpdateReviewConfig(cfg service.ReviewConfig) error {
	return a.svc.UpdateReviewConfig(cfg)
}

// LatestReviewReport returns the most recent completed review with its
// findings. The MCP twin is repotory_review_latest; this binding feeds the
// page, so both render the same rows (ADR-0053 D6).
func (a *App) LatestReviewReport(severities []string) (*service.ReviewSnapshot, error) {
	return a.svc.LatestReviewSnapshot(severities)
}

// RunReviewNow triggers a review from the UI. Parameters are primitives rather
// than a struct so the JSON-RPC bridge (no named-struct decoding) and the
// Wails binding accept the same call.
//
// A review is idempotent per day+scope: calling this twice returns the
// existing report unless force is set.
func (a *App) RunReviewNow(date, scope string, force, noAI, dryRun bool) (*service.ReviewResult, error) {
	opts := service.ReviewOptions{Scope: scope, Force: force, NoAI: noAI, DryRun: dryRun}
	if strings.TrimSpace(date) != "" {
		parsed, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(date), time.Local)
		if err != nil {
			return nil, err
		}
		opts.Date = parsed
	}
	ctx := a.context()
	// Write-classified: a client-role process forwards via the catalogue (the
	// dry-run flag rides along; a preview is computed on the writer too, one
	// path for both).
	if a.writers != nil && a.writers.DecideWrite("RunReviewNow") == writerapi.WriteForward {
		var res service.ReviewResult
		if err := a.writers.ExecuteInto(ctx, writerapi.MethodReviewRun, writerapi.ReviewRunArgs{
			Date: opts.Date, Scope: opts.Scope, DryRun: opts.DryRun,
			Force: opts.Force, NoAI: opts.NoAI,
		}, &res); err != nil {
			return nil, err
		}
		return &res, nil
	}
	return a.svc.RunReview(ctx, opts)
}

// ReviewNotifyCount is the rail dot's input: how many findings the configured
// threshold considers worth the user's attention (ADR-0053 D7). Zero means no
// dot. Desktop-only — an agent does not need to know what the user has not
// looked at yet.
func (a *App) ReviewNotifyCount() (int, error) {
	return a.svc.ReviewNotifyCount()
}

// GetAIAuditStatus reports the state of the AI call audit plugin (ADR-0030):
// whether auditing and the input/output reviews are on, how many rules are
// configured, and how many calls were recorded (and how many tripped a
// rule).
//
// The audit trail is a desktop-visible fact, not only an agent-facing one:
// the person who turned the gate on is the one who needs to see what it
// caught.
func (a *App) GetAIAuditStatus() (*service.AIAuditStatus, error) {
	return a.svc.GetAIAuditStatus()
}

// ListAICallAudit returns the most recent audited model calls, newest first.
// Prompts and replies are NOT included — the trail stores a hash and a size,
// never the text.
func (a *App) ListAICallAudit(limit int) ([]db.AICallLog, error) {
	return a.svc.ListAICallAudit(limit)
}

// AskStreamResult is the immediate acknowledgement of StartAskStream: the
// stream id the frontend uses to correlate the async events that follow.
type AskStreamResult = service.AskStreamResult

// StartAskStream launches the streaming evidence-backed ask and returns at
// once with a stream id; the answer then arrives progressively as UI events
// named "ai.ask.stream" (Wails events on the desktop), each payload tagged
// with that id:
//
//	{"stream_id": "...", "delta": "…"}                   ← content fragments
//	{"stream_id": "...", "done": true, "reply": "…",
//	 "evidence": {...}, "truncated": bool}               ← terminal success
//	{"stream_id": "...", "error": "…"}                   ← terminal failure
//
// Desktop-only transport: the browser/standalone runtime has no Wails event
// channel and uses the HTTP SSE endpoint (/api/ai/ask-stream) instead, so this
// binding is deliberately absent from the /api/rpc bridge (rpcBlockedMethods).
// The goroutine lifecycle (recover, deadline, dedup) lives in the service.
//
// `history` is the panel's own tail (oldest first), so a follow-up reaches the
// model with the exchange it refers to. It is a parameter rather than something
// the backend remembers because the panel is the one holding the conversation:
// the same questions reopened from local storage must continue the same way,
// and a second window must not inherit the first one's context.
func (a *App) StartAskStream(projectID int64, question string, history []service.AskTurn, skillName string) (*AskStreamResult, error) {
	return a.svc.StartAskStream(a.ctx, projectID, question, history, skillName, a.emitEvent)
}

// CancelAskStream stops an in-flight StartAskStream by the id it returned.
//
// Detaching the UI listener is not stopping the model: without this the request
// runs to completion and the tokens are spent on an answer nobody reads. The
// stream then settles as cancelled, not as a failure.
func (a *App) CancelAskStream(streamID string) error {
	return a.svc.CancelAskStream(streamID)
}

// FileAnswerAsPage closes ADR-0014's query loop: a good answer becomes a `query`
// wiki page linked to what it cited. evidence must be the SAME set the answer was
// generated from — refs are positional labels from that retrieval, so they can
// only be resolved against it (and an invented ref resolves to nothing).
func (a *App) FileAnswerAsPage(projectID int64, question, answer string, evidence *service.Evidence, citedRefs []string) (int64, error) {
	return a.svc.FileAnswerAsPage(projectID, question, answer, evidence, citedRefs)
}

// RunWikiLint runs ADR-0014 W4's five checks over projectID (0 = every page) and
// files findings as todos on the owning project. wantLLM asks for the
// model-backed contradiction/staleness pair, which additionally needs the
// wiki_lint_llm config key. It never rewrites a page — the whole safety argument
// for leaving lint on is that a finding is a suggestion with a checkbox on it.
func (a *App) RunWikiLint(projectID int64, wantLLM bool) (*service.WikiLintReport, error) {
	return a.svc.RunWikiLint(projectID, wantLLM)
}

// CompileNote runs the ingest-time compile for one note. Everything it writes
// lands as a pending page; nothing becomes searchable until a human approves it.
func (a *App) CompileNote(noteID int64) (*service.WikiCompileReport, error) {
	return a.svc.CompileNote(noteID)
}

// CompileProjectNotes compiles up to maxNotes notes of one project under one
// shared budget (<= 0 uses the default). Still a human action, never a timer.
func (a *App) CompileProjectNotes(projectID int64, maxNotes int) (*service.WikiCompileReport, error) {
	return a.svc.CompileProjectNotes(projectID, maxNotes)
}

// StartCompileJob queues a batch compile and returns the job id immediately: one
// note measured 173s on a local model, so this is the path the UI should use.
// CompileProjectNotes stays for callers that genuinely want to wait.
func (a *App) StartCompileJob(projectID int64, maxNotes int) (int64, error) {
	return a.svc.StartCompileJob(projectID, maxNotes)
}

// GetCompileJob is the poll endpoint for a single job's status and totals.
func (a *App) GetCompileJob(jobID int64) (*db.CompileJob, error) { return a.svc.GetCompileJob(jobID) }

// ListCompileJobs returns recent jobs (newest first) for the review panel.
// kind filters by queue ("compile" / "lint"); "" returns both, which is what the
// panel wants since it renders each row's own counters (see db.CompileJob.Kind).
func (a *App) ListCompileJobs(projectID int64, kind string, limit int) ([]db.CompileJob, error) {
	return a.svc.ListCompileJobs(projectID, kind, limit)
}

// StartLintJob enqueues the model-backed half of a lint pass and returns the job
// id without calling the model. Same shape as StartCompileJob and for the same
// measured reason: the model pass runs under a 10-minute ceiling, so a
// synchronous binding would either hang the UI or be cut off (ADR-0016 待决 ①).
func (a *App) StartLintJob(projectID int64) (int64, error) {
	return a.svc.StartLintJob(projectID)
}

// CancelCompileJob stops a job from taking further notes. An in-flight request is
// allowed to finish (its cost is already paid) — see ADR-0016 决策 3.
func (a *App) CancelCompileJob(jobID int64) (*db.CompileJob, error) {
	return a.svc.CancelCompileJob(jobID)
}

// ListPendingWikiPages is the review queue, each entry carrying its source notes
// and edges so a reviewer can compare before approving.
func (a *App) ListPendingWikiPages(projectID int64) ([]service.WikiPendingPage, error) {
	return a.svc.ListPendingWikiPages(projectID)
}

// ApproveWikiPage publishes a pending page into retrieval. This transition has no
// other caller: the compiler and lint cannot reach it.
func (a *App) ApproveWikiPage(pageID int64) error { return a.svc.ApproveWikiPage(pageID) }

// RejectWikiPage discards a pending page and its edges; it refuses approved pages.
// RejectWikiPage replaces a pending page with an error-page tombstone (its
// inbound links stay valid); it no longer deletes the row.
func (a *App) RejectWikiPage(pageID int64) error { return a.svc.RejectWikiPage(pageID) }

// ListRejectedWikiPages returns the error-page tombstones so the review tab can
// show what was rejected without hiding the nodes other pages still reference.
func (a *App) ListRejectedWikiPages(projectID int64) ([]service.WikiPendingPage, error) {
	return a.svc.ListRejectedWikiPages(projectID)
}

// DeleteCompiledPage permanently removes a never-published page (pending or
// rejected); the escape hatch that keeps rejected tombstones from piling up.
func (a *App) DeleteCompiledPage(pageID int64) error { return a.svc.DeleteCompiledPage(pageID) }

// ---- page scope: the project tier and the global tier (ADR-0031) ------------

// ListApprovedWikiPages is the scope surface's feed: the approved pages whose
// scope a human may widen (into the global tier) or narrow (back into a
// project).
func (a *App) ListApprovedWikiPages(projectID int64) ([]service.WikiPendingPage, error) {
	return a.svc.ListApprovedWikiPages(projectID)
}

// PromoteWikiPageToGlobal moves an approved page into the global tier, where it
// enters the L3 cross-project profile and becomes visible to every project's
// evidence gathering. There is no automatic path here: the global tier is a
// curated statement about how the user works, and only a human may make it.
func (a *App) PromoteWikiPageToGlobal(pageID int64) error {
	return a.svc.PromoteWikiPageToGlobal(pageID)
}

// AssignWikiPageProject moves a page back into a project tier — the inverse of
// the promotion, and what makes it reversible.
func (a *App) AssignWikiPageProject(pageID int64, projectID int64) error {
	return a.svc.AssignWikiPageProject(pageID, projectID)
}

// ---- approved page browsing (ADR-0032) --------------------------------------

// BrowseWikiPages returns the approved knowledge pages a reader may see, newest
// first. It is the /wiki feed: the pages a human has already approved, which
// until now had no reader of their own — they were only ever cited by the AI.
//
// The project scope means "that project's pages PLUS the global ones", the same
// visibility the evidence path grants (ADR-0031). Reading a page does NOT count
// as using it: access_count keeps meaning "surfaced into an answer's evidence".
func (a *App) BrowseWikiPages(projectID int64, limit int) ([]service.WikiPageSummary, error) {
	return a.svc.BrowseWikiPages(projectID, limit)
}

// SearchWikiPages searches the approved knowledge pages. Same retrieval the
// evidence path uses (approved-only, bm25, CJK relaxation) and the same scope,
// so what the answer cited and what the reader found cannot disagree.
func (a *App) SearchWikiPages(projectID int64, query string, limit int) ([]service.WikiPageSummary, error) {
	return a.svc.SearchWikiPages(projectID, query, limit)
}

// GetWikiPage returns one approved page with its body, its edges and the notes
// it was compiled from. It refuses a page that is not approved: the approval
// gate decides what may be read, not only what may be cited.
func (a *App) GetWikiPage(pageID int64) (*service.WikiPageDetail, error) {
	return a.svc.GetWikiPage(pageID)
}

// ---- knowledge graph: merge, communities, page history (ADR-0019/0020/0021) ----

// FindMergeCandidates returns the pairs of pages that look like the same concept
// twice. Structural only — no model, no vector, no writes — so the review page can
// call it on load and show what is waiting before anyone enables anything
// (ADR-0019 决策 2). topK <= 0 uses the default.
func (a *App) FindMergeCandidates(projectID int64, topK int) (*service.MergeCandidateReport, error) {
	return a.svc.FindMergeCandidates(projectID, topK)
}

// SuggestWikiLinks scans the provided text against approved wiki concepts and
// suggests candidate [[wikilinks]] that could be linked.
func (a *App) SuggestWikiLinks(projectID int64, content string) []service.WikiLinkSuggestion {
	return a.svc.SuggestWikiLinks(projectID, content)
}

// MergeWikiPages absorbs loserID into winnerID: the loser's edges and source notes
// move to the winner and the loser becomes a tombstone. The winner's row is not
// touched (ADR-0019 决策 5).
//
// This is the ONLY merge entry point in the product and it exists for a human click
// — no job, no ticker and no MCP tool reaches it, which is the ADR's central claim
// and is pinned by TestMergeHasNoAutoPath. Deliberately no MCP twin: letting an
// agent destroy knowledge is the one thing this layer must never allow.
func (a *App) MergeWikiPages(loserID, winnerID int64) (*db.MergeResult, error) {
	return a.svc.MergeWikiPagesInto(loserID, winnerID)
}

// RunCommunitySummary detects topics among a project's approved pages and files one
// pending synthesis page per topic (ADR-0020). Synchronous by decision (决策 8 /
// 待决 4): it is bounded to ten communities and one call each, and job-ifying it
// would require rebuilding compile_jobs for a CHECK value.
//
// projectID 0 is the GLOBAL tier, not "every project" — so the review page must
// require an explicit project, exactly as StartCompileJob and StartLintJob do.
func (a *App) RunCommunitySummary(projectID int64) (*service.WikiCommunityReport, error) {
	return a.svc.RunCommunitySummary(projectID)
}

// ResolveWorkspacePath answers "which project is this folder, and which
// repository inside it" — the four-tier path resolution shared with the MCP tools.
//
// It exists as a binding so the IDE chrome can DISPLAY what was matched instead of
// reimplementing the matching in TypeScript. Two copies of "which project owns
// this directory" is precisely how an agent and the sidebar end up disagreeing
// about what knowledge a session gets. Read-only, and no MCP twin: an agent does
// not need it, because repotory_context takes `path` and resolves internally.
func (a *App) ResolveWorkspacePath(path string) (*service.ProjectResolution, error) {
	// Same limit as the agent-facing path argument, from the same package: the two
	// surfaces must not disagree about how long a path they will look at.
	if len(path) > bounds.MaxPathLen {
		return nil, fmt.Errorf("%s", bounds.TooLong("path", len(path), bounds.MaxPathLen))
	}
	return a.svc.ResolveProjectByPath(path), nil
}

// BindWorkspaceToProject files the IDE's workspace folder under a project.
//
// ADR-0044 decision 6. The read-only twin above tells the panel what the
// folder resolves to; when that is "nothing", this is the way forward — the
// user picks a project and the folder becomes a repository of it, so the next
// resolution hits repository-exact on its own.
//
// It is a WRITE, so it has no MCP twin: which project a workspace belongs to
// is a human decision, exactly like MoveNote's reasoning (re-filing knowledge
// is not something an agent may do to itself).
func (a *App) BindWorkspaceToProject(path string, projectID int64) (*service.ProjectResolution, error) {
	// Same limit as the read-only twin, from the same package: the two
	// surfaces must not disagree about how long a path they will look at.
	if len(path) > bounds.MaxPathLen {
		return nil, fmt.Errorf("%s", bounds.TooLong("path", len(path), bounds.MaxPathLen))
	}
	return a.svc.BindRepositoryToProject(path, projectID)
}

// ListWikiPageVersions returns a page's approved-content snapshots, newest first
// (ADR-0021). Read-only, and the writer is a database trigger rather than a call
// anyone can forget to make.
func (a *App) ListWikiPageVersions(pageID int64) ([]db.PageVersion, error) {
	return a.svc.ListWikiPageVersions(pageID)
}

// DiffWikiPageVersion compares one snapshot against the page's current content, in
// the same line-diff format as DiffNoteVersions so one component renders both.
func (a *App) DiffWikiPageVersion(pageID, versionID int64) (string, error) {
	return a.svc.DiffWikiPageVersion(pageID, versionID)
}

// LayeredProjectContext assembles project memory from most stable to least
// (L3 cross-project profile, L2 project scenario, L1 curated notes, L0 raw
// transcripts) under per-layer budgets. An empty query means orientation only, so
// no note retrieval happens at all; raw transcripts are included only when a
// caller explicitly asks (ADR-0014 决策 6). Read-only.
//
// projectID 0 is the unscoped case, and it is a scope of its own: L2 then
// holds the whole-library catalog instead of one project's scenario
// (ADR-0040 决策 1).
func (a *App) LayeredProjectContext(projectID int64, query string, includeTranscripts bool) (*service.LayeredMemory, error) {
	if projectID < 0 {
		return nil, fmt.Errorf("project id must be >= 0 (0 = whole-library scope)")
	}
	return a.svc.BuildLayeredMemory(context.Background(), projectID, query, service.DefaultLayerBudget, includeTranscripts), nil
}

// ListAIModels probes the endpoint's /models (with path candidates and the
// localhost fallback) using the form's current values — no save required.
// ResolvedBaseURL is the base that actually worked, so the UI can adopt it.
func (a *App) ListAIModels(baseURL, apiKey string) (*aiclient.ModelListResult, error) {
	return aiclient.ListModels(baseURL, apiKey)
}

// TestAIChat verifies a specific model responds to a minimal completion,
// using the form's current values.
func (a *App) TestAIChat(baseURL, model, apiKey string) (*aiclient.TestResult, error) {
	return aiclient.TestChat(baseURL, model, apiKey)
}

// TestAIChatConfigured verifies the SAVED provider. The settings form cannot
// know the stored API key (GetConfig masks it), so "test what is actually
// configured" is a distinct binding, not a client-side echo of a masked value.
func (a *App) TestAIChatConfigured() (*aiclient.TestResult, error) {
	return a.svc.TestAIChatConfigured()
}

// ListAIModelsConfigured lists the SAVED provider's models, same rationale as
// TestAIChatConfigured.
func (a *App) ListAIModelsConfigured() (*aiclient.ModelListResult, error) {
	return a.svc.ListAIModelsConfigured()
}

// ListEmbeddingModels lists the embedding endpoint's models using the form's
// current values, filtered down to embedding-shaped ids when any match.
func (a *App) ListEmbeddingModels(baseURL, apiKey string) (*aiclient.ModelListResult, error) {
	return a.svc.ListEmbeddingModels(baseURL, apiKey)
}

// ListEmbeddingModelsConfigured lists the SAVED embedding endpoint's models;
// same stored-key rationale as ListAIModelsConfigured.
func (a *App) ListEmbeddingModelsConfigured() (*aiclient.ModelListResult, error) {
	return a.svc.ListEmbeddingModelsConfigured()
}

// TestEmbedding verifies an embedding endpoint responds with a vector using
// the form's current values, and reports the width it returned — the number
// every index rebuild will be sized to.
func (a *App) TestEmbedding(baseURL, model, apiKey string) (*service.EmbeddingTestResult, error) {
	return a.svc.TestEmbedding(baseURL, model, apiKey)
}

// TestEmbeddingConfigured verifies the SAVED embedding provider; same
// stored-key rationale as TestAIChatConfigured.
func (a *App) TestEmbeddingConfigured() (*service.EmbeddingTestResult, error) {
	return a.svc.TestEmbeddingConfigured()
}

// CheckUpdate asks GitHub Releases whether a newer stable version exists.
// Advisory only: it never downloads or installs anything — the result
// drives a card in Settings → Updates whose button opens the release page
// in the system browser. An agent twin is deliberately absent (see the
// binding surface registry): an update check is desktop-app
// self-maintenance, and headless/MCP users update through their own
// deployment channel.
func (a *App) CheckUpdate() (*service.UpdateInfo, error) {
	return a.svc.CheckUpdate()
}

// CheckComponentUpdates reports every shipping component's installed version
// against the latest release, together with the upgrade command matching its
// install method. Read-only: it runs no installer and changes no file.
func (a *App) CheckComponentUpdates() ([]service.ComponentUpdate, error) {
	return a.svc.CheckComponentUpdates()
}

// RunComponentUpdate executes the upgrade command this app generated for one
// component. The command is re-derived from the current install state, never
// accepted from the caller. Desktop-only and human-gated (see surface.go).
func (a *App) RunComponentUpdate(id string) (*service.ComponentUpdateResult, error) {
	return a.svc.RunComponentUpdate(id)
}

// StartUpdateDownload fetches the release bundle for this platform into a
// local file and verifies its SHA256 against the digest the release API
// publishes for that asset.
//
// It does NOT install anything: the app never writes into the directory its
// own binary lives in. The verified file is handed to the OS installer by
// OpenDownloadedUpdate, so the user performs the install with the same
// consent they give a browser download.
//
// url, fileName, sha256 and version come straight out of the UpdateInfo the
// check returned; the backend rejects anything that is not https. The version
// goes into the file name, so the bundle the user finds in Downloads says
// which release it is.
func (a *App) StartUpdateDownload(url, fileName, sha256, version string) error {
	return a.svc.StartUpdateDownload(url, fileName, sha256, version)
}

// UpdateDownloadState returns the progress of the current (or last) update
// download: phase, bytes, total, speed and ETA.
func (a *App) UpdateDownloadState() service.DownloadState {
	return a.svc.UpdateDownloadState()
}

// CancelUpdateDownload aborts an in-flight update download.
func (a *App) CancelUpdateDownload() error {
	return a.svc.CancelUpdateDownload()
}

// OpenDownloadedUpdate hands the downloaded bundle to the OS so the user can
// install it (mounts the .dmg on macOS, reveals the folder elsewhere).
func (a *App) OpenDownloadedUpdate(path string) error {
	return a.svc.OpenDownloadedUpdate(path)
}

// RevealDownloadedUpdate shows the downloaded bundle in the OS file manager,
// selected — the answer to "where did that download go?".
func (a *App) RevealDownloadedUpdate(path string) error {
	return a.svc.RevealDownloadedUpdate(path)
}

// EjectInstallerVolume unmounts the installer disk image on macOS.
//
// A mounted DMG shows up as a second "Cinder" in the Finder sidebar, and
// closing its window does not unmount it. The app ejects it automatically
// once it detects the install; this is the user's manual way to do the same
// thing. It reports whether a volume was actually ejected.
func (a *App) EjectInstallerVolume() (bool, error) {
	return a.svc.EjectInstallerVolume()
}

// GetInstallInfo reports where this build is installed and where update
// bundles are written.
//
// It exists because "where did it install?" and "where did the download
// go?" used to have no answer inside the app: the bundle landed in a hidden
// config directory, and the install path appeared nowhere.
func (a *App) GetInstallInfo() *service.InstallInfo {
	return a.svc.InstallInfo()
}

// OpenBrowserURL opens a URL in the system browser. Exists for the update
// card's download button: a Wails webview navigating to an external page
// would trap the user inside the app window, and window.open from the
// webview has no route to the OS browser in Wails v2.
func (a *App) OpenBrowserURL(rawURL string) error {
	u, err := url.ParseRequestURI(rawURL)
	if err != nil || u.Scheme != "https" {
		return fmt.Errorf("refusing to open non-https URL: %q", rawURL)
	}
	if a.open == nil || a.ctx == nil {
		return fmt.Errorf("browser open unavailable outside the desktop runtime")
	}
	a.open(a.ctx, rawURL)
	return nil
}

// IntegrityReport runs the six read-only data checks and returns their
// structured results. It is the workbench twin of the repotory_integrity MCP
// tool: FTS drift is the one failure that makes search quietly miss notes,
// and until now the only way to see it was a terminal.
func (a *App) IntegrityReport() *integrity.Report {
	return a.svc.RunIntegrityChecks()
}

// RecordAnswerFeedback persists a human vote on an AI answer together with the
// citations it used. An agent must not grade its own output, so this binding is
// deliberately desktop-only; the vote only retunes future retrieval ranking.
func (a *App) RecordAnswerFeedback(question, answer string, vote int, refs []string) error {
	return a.svc.RecordAnswerFeedback(question, answer, vote, refs)
}

// ImportSkillZip opens the desktop file dialog and imports the chosen skill
// package. Cancelling the dialog returns (nil, nil). Script execution stays
// opt-in per package (S2).
func (a *App) ImportSkillZip() (*db.SkillRecord, error) {
	if a.picker == nil || a.ctx == nil {
		return nil, fmt.Errorf("skill import requires the desktop file dialog")
	}
	zipPath, err := a.picker(a.ctx, "选择技能包 zip", "Zip 文件 (*.zip)", "*.zip", false)
	if err != nil || zipPath == "" {
		return nil, err
	}
	rec, err := a.svc.ImportSkillZip(zipPath)
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// ListSkills returns imported skill metadata.
func (a *App) ListSkills(enabledOnly bool) ([]db.SkillRecord, error) {
	return a.svc.ListSkills(enabledOnly)
}

// ListLocalSkills scans this machine's other agent skill directories and
// returns discoverable packages, marking those already installed. Read-only.
func (a *App) ListLocalSkills() ([]service.LocalSkillCandidate, error) {
	return a.svc.DiscoverLocalSkills()
}

// InstallLocalSkill copies a discovered package from a local agent directory
// into Cinder's own skills root, reusing the zip import's security checks.
func (a *App) InstallLocalSkill(sourcePath string) (*db.SkillRecord, error) {
	rec, err := a.svc.InstallLocalSkill(sourcePath)
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// ToggleSkill enables or disables one imported skill package.
func (a *App) ToggleSkill(name string, enabled bool) error {
	return a.svc.ToggleSkill(name, enabled)
}

// UninstallSkill removes an imported skill's metadata and assets.
func (a *App) UninstallSkill(name string) error {
	return a.svc.UninstallSkill(name)
}

// SetSkillScriptsAllowed grants or revokes restricted script execution for
// one imported package (S2, default off).
func (a *App) SetSkillScriptsAllowed(name string, allowed bool) error {
	return a.svc.ToggleSkillScripts(name, allowed)
}

// ListSkillFiles lists the files inside one enabled skill package.
func (a *App) ListSkillFiles(name string) ([]string, error) {
	return a.svc.SkillFiles(name)
}

// RunSkillScript executes one scripts/*.py file under the skill root with a
// minimal environment, bounded output and an audit record.
func (a *App) RunSkillScript(name, script string, args []string) (*service.SkillRunResult, error) {
	res, err := a.svc.SkillRunScript(a.context(), name, script, args, "settings")
	return &res, err
}

// ListSkillRuns returns recent audited script executions.
func (a *App) ListSkillRuns(limit int) ([]db.SkillRunRecord, error) {
	return a.svc.ListSkillRuns(limit)
}

// PrepareSkillApproval runs the package's read-only entry script declared in
// its manifest and stores the pending approval card shown in Settings (S2 #8).
// inputsJSON is the declared gate arguments as a JSON object of key/value strings.
func (a *App) PrepareSkillApproval(skill string, inputsJSON string) (*db.SkillApprovalRecord, error) {
	inputs := map[string]string{}
	if strings.TrimSpace(inputsJSON) != "" {
		raw := map[string]any{}
		if err := json.Unmarshal([]byte(inputsJSON), &raw); err != nil {
			return nil, fmt.Errorf("invalid inputs JSON: %w", err)
		}
		for k, v := range raw {
			inputs[k] = fmt.Sprint(v)
		}
	}
	rec, err := a.svc.PrepareSkillApproval(a.context(), skill, inputs)
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// ListSkillApprovals returns recent approval cards, newest first.
func (a *App) ListSkillApprovals(skill string, limit int) ([]db.SkillApprovalRecord, error) {
	return a.svc.ListSkillApprovals(skill, limit)
}

// ConfirmSkillApproval records the human decision on one pending card.
// decisionJSON is the approval decision as a JSON object; its structure is
// declared by the skill manifest, not a fixed service shape.
func (a *App) ConfirmSkillApproval(id int64, decisionJSON string) (*db.SkillApprovalRecord, error) {
	var decision map[string]any
	if err := json.Unmarshal([]byte(decisionJSON), &decision); err != nil {
		return nil, fmt.Errorf("invalid decision JSON: %w", err)
	}
	rec, err := a.svc.ConfirmSkillApproval(id, decision)
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// WriteSkillReport generates the whitelisted report files in a fresh
// timestamped directory from one approved card (S2 #9-#10).
func (a *App) WriteSkillReport(planID int64, findingsJSON, coverageCSV, itemFactsJSON string) (*service.SkillReportResult, error) {
	res, err := a.svc.SkillWriteReport(planID, findingsJSON, coverageCSV, itemFactsJSON)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// SkillGitUpdatesEnabled reports the global default-off opt-in for controlled
// Fetch/Checkout (S3 #11).
func (a *App) SkillGitUpdatesEnabled() bool {
	return a.svc.SkillGitUpdatesEnabled()
}

// SetSkillGitUpdatesEnabled enables or disables controlled git updates.
func (a *App) SetSkillGitUpdatesEnabled(enabled bool) error {
	return a.svc.SetSkillGitUpdatesEnabled(enabled)
}

// RunSkillControlledUpdate runs one fetch or checkout for a single work item
// of an approved card, marked blocked and audited on failure.
func (a *App) RunSkillControlledUpdate(planID int64, itemKey, action string) (*db.SkillExternalAudit, error) {
	rec, err := a.svc.SkillControlledUpdate(a.context(), planID, itemKey, action)
	return &rec, err
}

// ListSkillExternalAudits returns recent controlled external actions for one card.
func (a *App) ListSkillExternalAudits(planID int64, limit int) ([]db.SkillExternalAudit, error) {
	return a.svc.ListSkillExternalAudits(planID, limit)
}

// ListSkillApprovalItems returns the per-item coverage/update state.
func (a *App) ListSkillApprovalItems(planID int64) ([]db.SkillApprovalItem, error) {
	return a.svc.SkillListApprovalItems(planID)
}

// SetSkillApprovalItem records one work item's review state for coverage and resume.
func (a *App) SetSkillApprovalItem(planID int64, itemKey, status, commitSHA, note string) ([]db.SkillApprovalItem, error) {
	return a.svc.SetSkillApprovalItem(planID, itemKey, status, commitSHA, note)
}

// ResumeSkillApproval summarises remaining and blocked items from persisted
// progress without running any git or source operation.
func (a *App) ResumeSkillApproval(planID int64) (map[string]any, error) {
	return a.svc.ResumeSkillApproval(planID)
}

// SendSkillReportToInbox files one written report as an open inbox todo,
// reusing the existing todo writer (ADR-0091, S3 #13).
func (a *App) SendSkillReportToInbox(planID int64, projectID int64) (*domain.Todo, error) {
	return a.svc.SkillSendReportToInbox(planID, projectID)
}

// PickPath opens a native file or folder picker for skill workbench paths.
// kind is "dir" for a directory, anything else for a file.
func (a *App) PickPath(kind string) (string, error) {
	if a.picker == nil || a.ctx == nil {
		return "", fmt.Errorf("path selection requires the desktop file dialog")
	}
	if kind == "dir" {
		return a.picker(a.ctx, "选择文件夹", "", "", true)
	}
	return a.picker(a.ctx, "选择文件", "所有文件", "*", false)
}

// GetSkillCleanupPolicy returns the optional idle-cleanup policy (default OFF).
func (a *App) GetSkillCleanupPolicy() (*service.SkillCleanupPolicy, error) {
	p, err := a.svc.SkillCleanupPolicy()
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// SetSkillCleanupPolicy validates and saves the cleanup policy JSON object.
func (a *App) SetSkillCleanupPolicy(policyJSON string) (*service.SkillCleanupPolicy, error) {
	p, err := a.svc.SetSkillCleanupPolicy(policyJSON)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// PreviewSkillCleanup computes candidates for the policy or a JSON name list.
func (a *App) PreviewSkillCleanup(namesJSON string) ([]service.SkillCleanupCandidate, error) {
	names, err := parseSkillNameList(namesJSON)
	if err != nil {
		return nil, err
	}
	return a.svc.SkillCleanupPreview(names)
}

// CleanupUnusedSkills moves matching packages to local trash. An empty
// namesJSON runs the configured policy; a JSON name list cleans those skills.
func (a *App) CleanupUnusedSkills(namesJSON string) (*service.SkillCleanupResult, error) {
	names, err := parseSkillNameList(namesJSON)
	if err != nil {
		return nil, err
	}
	res, err := a.svc.SkillCleanupRun(len(names) == 0, names)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// SkillBulkAction applies enable/disable/revoke_scripts/cleanup to a batch.
func (a *App) SkillBulkAction(action, namesJSON string) (*service.SkillBulkResult, error) {
	names, err := parseSkillNameList(namesJSON)
	if err != nil {
		return nil, err
	}
	res, err := a.svc.SkillBulkAction(action, names)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// ListSkillCleanupLog returns recent removal records for the management UI.
func (a *App) ListSkillCleanupLog(limit int) ([]db.SkillCleanupLogRecord, error) {
	return a.svc.ListSkillCleanupLog(limit)
}

func parseSkillNameList(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var names []string
	if err := json.Unmarshal([]byte(raw), &names); err != nil {
		return nil, fmt.Errorf("invalid skill name list JSON: %w", err)
	}
	return names, nil
}
