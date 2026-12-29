// api/types.ts — Payload types shared between the Wails bindings and the
// (standalone-dev) HTTP fallback. Mirrors the Go types in internal/domain and
// internal/service.

export interface Project {
  id: number
  name: string
  root_path: string
  level_override: number
  is_auto_grouped: boolean
  is_starred: boolean
  created_at: string
  // 'scanned' | 'import_placeholder' | 'default' (ADR-0023). The dashboard shows
  // placeholder/default buckets with a badge so unfiled knowledge is visible.
  // Optional only so pre-existing test mocks keep compiling — the Go binding
  // always sends it (json tag, no omitempty), so runtime values are never absent.
  project_kind?: string
  repo_count: number
  total_added: number
  total_deleted: number
  my_added: number
  my_deleted: number
  my_files: number
  // 7-day personal additions over the window ending on the same anchor date as
  // my_added. Surfaces that rank by "recent" activity (the search page's hot
  // projects) must use this: my_added is a single-day metric and reads 0 on any
  // day without personal commits, which would silently rank alphabetically.
  my_added_7d: number
  is_workday: boolean
  below_standard: boolean
}

export interface MergeSibling {
  id: number
  name: string
  root_path: string
  repos: number
  notes: number
  todos: number
}

// What a "merge up" would swallow. Built server-side from the same listing the
// merge consumes, so the confirmation dialog cannot understate the damage.
export interface MergePreview {
  target_id: number
  target_name: string
  new_root: string
  siblings: MergeSibling[]
  repos: number
  notes: number
  todos: number
}

export interface ProjectDetail {
  id: number
  name: string
  root_path: string
  level_override: number
  is_auto_grouped: boolean
  // See Project.project_kind — always present from Go, optional for mocks.
  project_kind?: string
  repos: RepoInfo[]
}

// OrganizeGroup mirrors internal/domain.OrganizeGroup (ADR-0023): a landing
// project (import placeholder / the default bucket) that still holds unfiled
// notes, offered for reassignment in the knowledge-base organize view.
export interface OrganizeGroup {
  project_id: number
  name: string
  root_path: string
  kind: string
  note_count: number
  repo_bound: boolean
}

export interface RepoInfo {
  id: number
  path: string
  project_id: number
  last_scanned_at: string
  stats: DailyStat[]
  /** Browsable commit log for the repo's origin remote; '' when it has none. */
  web_url?: string
}

/**
 * One commit, read from git on demand. `hash` is the full SHA — it is what
 * makes a row actionable (cherry-pick, forge search), so the UI exposes it for
 * copy rather than treating the commit as read-only text.
 */
export interface RepoCommit {
  hash: string
  time: string
  message: string
  author: string
  repo: string
  branch: string
}

/** One page of the searchable commit log; total counts all matches. */
export interface CommitPage {
  items: RepoCommit[]
  total: number
  offset: number
  limit: number
}

export interface CommitDiffLine {
  kind: 'add' | 'del' | 'context'
  text: string
  old_no?: number
  new_no?: number
}

export interface CommitDiffHunk {
  header: string
  old_start: number
  new_start: number
  lines: CommitDiffLine[]
}

export interface CommitDiffFile {
  path: string
  old_path?: string
  status: string
  binary: boolean
  added: number
  deleted: number
  hunks: CommitDiffHunk[]
}

export interface CommitDiff {
  sha: string
  repo: string
  files: CommitDiffFile[]
}

export interface FileSnapshot {
  path: string
  content: string
  exists: boolean
}

export interface DailyStat {
  id: number
  repository_id: number
  stat_date: string
  author: string
  files_changed: number
  lines_added: number
  lines_deleted: number
}

export interface QueryProjectStatsBatchResult {
  project_id: number
  project: string
  date: string
  total: {
    lines_added: number
    lines_deleted: number
    files_changed: number
  }
  by_author: Record<string, Record<string, number>>
  repos: Array<{
    repo_id: number
    path: string
    name: string
  }>
}

export interface Summary {
  date: string
  repo_count: number
  total_files: number
  total_added: number
  total_deleted: number
  my_added: number
  my_deleted: number
  my_files: number
  is_workday: boolean
}

export interface AppConfig {
  config: Record<string, string>
  scan_roots: string[]
}

/**
 * State of the AI call audit plugin (ADR-0030).
 *
 * The counters are read from the recent-call window, not from the whole
 * table: the table has no retention policy (an audit trail that can be
 * quietly pruned is not one), so a lifetime count is not available by
 * design.
 */
export interface AIAuditStatus {
  audit_enabled: boolean
  review_input: boolean
  review_output: boolean
  /** Total active rules: user rules + presets when enabled. */
  rule_count: number
  /** How many of rule_count are the built-in preset library (ADR-0068). */
  preset_count: number
  call_count: number
  blocked_count: number
  flagged_count: number
  surface: string
  table_exists: boolean
  /** Built-in credential/PII presets appended to exit-side review (opt-in). */
  presets_enabled: boolean
  /** Entry-side masking of the same patterns at note-write time (opt-in). */
  redact_enabled: boolean
  /**
   * The retention POLICY as a machine-readable token ("append_only"), not a
   * sentence. The UI renders it in the reader's own language.
   */
  retention: string
}

/**
 * One audited model call.
 *
 * There is deliberately no prompt or response field: the audit trail stores
 * a SHA-256 hash and a character count, never the text. That is what keeps
 * the trail from becoming a second copy of the knowledge base.
 */
export interface AICallLogEntry {
  id: number
  created_at: string
  surface: string
  endpoint: string
  model: string
  prompt_hash: string
  prompt_chars: number
  response_chars: number
  input_verdict: string
  output_verdict: string
}

export interface Todo {
  id: number
  project_id: number
  title: string
  completed: boolean
  priority: number
  sort_order: number
  created_at: string
  updated_at: string
}

export type NoteKind = 'knowledge' | 'log' | 'idea' | 'other'

export interface Note {
  id: number
  project_id: number
  title: string
  content: string
  tags: string
  kind: string
  pinned: boolean
  source: string
  // Derived display bucket of `source` (ADR-0022 决策 4): "agent-import" |
  // "user-conversation" | "project-extract" | "manual". Filled by the server,
  // never computed here — one mapping, one truth.
  source_type?: string
  // The topic this note is filed under, inside its project (schema v27:
  // project -> topic -> note). topic_id is 0 when the note has no topic —
  // a legitimate state, since every note written before v27 has none.
  topic_id: number
  // The topic's display name, filled by the server alongside topic_id.
  topic_name?: string
  // Optimistic-lock counter (schema v31, ADR-0057). The editor posts it back
  // on save so a concurrent write is reported as a conflict instead of being
  // overwritten. Optional because a browser tab can be talking to a headless
  // server that predates the column; the editor sends 0 ("no check") in that
  // case rather than blocking the save.
  version?: number
  sort_order: number
  created_at: string
  updated_at: string
}

// NoteTopic is one topic of one project — the layer between a project and the
// notes filed under it (schema v27). A topic belongs to exactly one project,
// so the same subject name in two projects is two topics.
export interface NoteTopic {
  id: number
  project_id: number
  name: string
  description: string
  sort_order: number
  // How many notes are filed under this topic.
  note_count: number
  created_at: string
  updated_at: string
}

// A note joined with its parent project, for the global knowledge hub.
export interface NoteWithProject extends Note {
  project_name: string
  root_path: string
}

// ---- The note AI layer (schema v33) ---------------------------------------
//
// The insight layer answers three questions a card used to leave to the
// reader: what is this note about (summary), what does it connect to
// (related), and why (shared terms). The reason is shipped as evidence —
// terms, same-topic/same-project flags — rather than a sentence, because the
// sentence has to be phrased in the reader's language, not the server's.

/** A note as a cross-reference: enough to label a chip and link it. */
export interface NoteRef {
  id: number
  project_id: number
  project_name?: string
  title: string
}

/** Another note judged relevant, with the evidence for the judgement. */
export interface RelatedNote extends NoteRef {
  /** Dice overlap of the two notes' weighted terms, rounded to 0.01. */
  score: number
  /** The terms the two notes share — what the UI shows as "why". */
  shared?: string[]
  same_topic?: boolean
  same_project?: boolean
}

/** One note's AI layer. Summary is absent until one has been generated. */
export interface NoteInsight {
  note_id: number
  summary?: string
  keywords?: string[]
  related?: RelatedNote[]
  /** Served from the cache — no model call was made for it. */
  cached: boolean
  /** The note changed after its summary was written. */
  stale?: boolean
}

/** Result of one batch summary call. */
export interface NoteInsightGeneration {
  insights: NoteInsight[]
  /** Notes the model returned nothing usable for. */
  failed: number
  /** Non-fatal caveat: truncation, protocol miss, notes left over. */
  warning?: string
}

/** A suspected duplicate pair, with the terms the two notes share. */
export interface NoteDuplicate {
  a: NoteRef
  b: NoteRef
  score: number
  shared?: string[]
}

/**
 * One card of the knowledge page's handoff timeline: the reader view over
 * every handoff note in the knowledge base, newest first. The excerpt is the
 * body collapsed to one line (the ring's cards stay content-free by design —
 * this is the view that actually reads).
 */
export interface HandoffTimelineEntry {
  note_id: number
  project_id: number
  project_name: string
  title: string
  excerpt: string
  created_at: string
  updated_at: string
  auto_captured: boolean
}

/**
 * One card of the knowledge page's session timeline: the reader view over
 * every imported session log (kind=log), newest first. `source` is the
 * importer that produced the transcript (codex / opencode / codebuddy /
 * cursor / hermes) — the one provenance bit a log card needs; the excerpt is
 * the cleaned first-prompt line, never the envelope or metadata preamble.
 */
export interface SessionLogTimelineEntry {
  note_id: number
  project_id: number
  project_name: string
  source: string
  title: string
  excerpt: string
  created_at: string
  updated_at: string
}

export interface NoteVersion {
  id: number
  note_id: number
  // The note version this snapshot is the state of. 0 means it was recorded
  // before schema v31, whose rows hold post-edit content and cannot be mapped
  // back to a version number.
  version?: number
  title: string
  content: string
  tags: string
  kind: string
  created_at: string
}

/**
 * The AI's tidying proposal for one note (internal/service/note_organize.go).
 * A PROPOSAL, never a write: the caller puts it into the note editor and the
 * user's own save lands it. `warning` carries non-fatal caveats (a truncated
 * reply, a model that ignored the output protocol) that must be shown next to
 * the draft rather than swallowed.
 */
export interface NoteOrganizeResult {
  note_id: number
  title: string
  content: string
  tags: string
  warning?: string
}

export interface Tech {
  name: string
  category: string
}

export interface LanguageStat {
  language: string
  count: number
}

export interface Dependency {
  name: string
  version: string
  source: string
}

export interface TopContributor {
  author: string
  count: number
}

export interface ActivityStat {
  total_commits: number
  active_days: number
  last_commit_date: string
  commit_rate_30d: number
  active_months: number
}

export interface RecentCommit {
  time: string
  message: string
  author: string
  repo: string
  branch: string
}

export interface ProjectOverview {
  readme_excerpt: string
  tech_stack: Tech[]
  languages: LanguageStat[]
  dependencies: Dependency[]
  top_contributors: TopContributor[]
  activity: ActivityStat | null
  recent_commits: RecentCommit[]
  cached: boolean
}

export interface ImportResult {
  synced: number
  updated: number
  skipped: number
}

export interface SearchHit {
  type: 'note' | 'todo'
  id: number
  project_id: number
  project_name: string
  title: string
  snippet: string
  tags?: string
  updated_at: string
  /** Channels that surfaced this hit, in fusion-stage order (ADR-0072). */
  recall?: ('lexical' | 'semantic' | 'temporal')[]
  /** Derived source bucket of note hits (ADR-0022); empty for todos. */
  source_type?: string
}

export interface TodoCount {
  project_id: number
  count: number
  total: number
}

export interface NoteCount {
  project_id: number
  count: number
}

export interface HeatmapDay {
  date: string
  lines_added: number
  lines_deleted: number
  commits: number
}

export interface HeatmapResponse {
  days: HeatmapDay[]
}

export interface StatusBarData {
  current_time: string
  last_commit_time: string
  last_commit_repo: string
  last_commit_branch: string
  last_commit_msg: string
}

export interface ScanStatus {
  running: boolean
  backfilling: boolean
  message: string
  progress: number
  total: number
}

export interface SourceStatus {
  name: string
  plugin: string
  detected: boolean
  enabled: boolean
  detail: string
  // Derived display bucket: 'agent-import' | 'user-conversation' |
  // 'project-extract' | 'manual' (mirrors runtime.SourceType).
  type: string
  // Per-source sync trail (ADR-0022 决策 3). The round-level status says
  // "the last sync had a problem"; these say WHICH source and when.
  last_run?: string
  last_error?: string
  // How many documents the last import REFUSED to produce (a file it could
  // not read or parse). Zero means "nothing new to import"; non-zero means
  // the importer is broken in a way that does not raise — the case that used
  // to be invisible (the 2026-10-18 opencode incident).
  failed?: number
  // A bounded sample of the rejection reasons.
  errors?: string[]
}

export interface ImportRun {
  created: number
  updated: number
  skipped: number
  // Documents the importer refused to produce (files it could not read or
  // parse). Non-zero means the source is broken, not idle.
  failed?: number
  // A bounded sample of the rejection reasons.
  errors?: string[]
}

export interface ImportPreviewItem {
  title: string
  action: 'create' | 'update' | 'skip'
  project_id: number
}

// What a knowledge source WOULD import, classified without writing anything
// (ADR-0011 decision 4 dry-run).
export interface ImportPreview {
  source: string
  created: number
  updated: number
  skipped: number
  items: ImportPreviewItem[]
}

// KnowledgeSyncStatus reports the periodic knowledge sync's last round
// (matches Go service.KnowledgeSyncStatus).
export interface KnowledgeSyncStatus {
  last_run: string
  last_error: string
}

// HandoffEntry is one row of the first-screen memory ring (D25): a handoff
// note as a content-free entry point. note_id is the deep-link target —
// /project/:id?tab=notes&noteId=<note_id> opens that exact note in the
// project's notes tab, not the project overview. Matches Go service.HandoffEntry.
export interface HandoffEntry {
  note_id: number
  project_id: number
  project_name: string
  title: string
  updated_at: string
  auto_captured: boolean
}

// HandoffResult is what a session capture persists (matches Go service.HandoffResult).
export interface HandoffResult {
  note_id: number
  title: string
  tags: string
  // True when this write described a session that already has a handoff and
  // was absorbed by it (ADR-0057 D1): note_id is the existing note, nothing new
  // was written.
  deduped?: boolean
}
export interface ImportCompletedEvent {
  source: string
  created: number
  updated: number
  skipped: number
  error?: string
}

// Evidence layer (ADR-0014 M6-W2): the retrieved, citable context an AI answer
// was built from, plus the budget accounting that shaped it.
export interface EvidenceItem {
  ref: string // "P1" / "N2" — positional label from this retrieval only
  // 'todo' never comes from the server (GatherEvidence emits page|note only);
  // it marks the local no-AI fallback cards built from SearchAll hits.
  type: 'page' | 'note' | 'todo'
  id: number
  project_id?: number
  project_name?: string
  title: string
  slug?: string
  kind: string
  snippet: string
  rank: number
  source_path?: 'fts' | 'graph' | 'semantic' | 'fact' | string
}

export interface Evidence {
  items: EvidenceItem[]
  dropped: number
  elapsed_ms: number
  truncated: boolean
}

export interface EvidenceAnswer {
  reply: string
  evidence: Evidence
  // True when the server cut the reply off (finish_reason "length") instead of
  // the model finishing. A half-sentence answer is indistinguishable from a
  // complete one on screen, so the panel has to say so itself.
  truncated?: boolean
  // Files the model generated during the ask (skill workspace files and
  // review report directories), rendered separately from the reply text.
  artifacts?: SkillArtifact[]
}

/** One file the skill tools generated during an ask (ADR-0098). */
export interface SkillArtifact {
  kind: 'file' | 'report'
  skill: string
  /** Workspace-relative path for kind "file"; the report directory for "report". */
  path?: string
  /** Absolute workspace or report directory. */
  dir?: string
  /** Report file names (kind "report"). */
  files?: string[]
  bytes?: number
}

// --- Wiki review & compile jobs (ADR-0015 / ADR-0016) -----------------------
// Shapes mirror internal/db.WikiPage / PageEdge / CompileJob and
// internal/service.WikiPendingPage. Kept here rather than inlined so the review
// tab and the endpoints agree on one definition.

export interface WikiPage {
  id: number
  slug: string
  title: string
  kind: string
  project_id: number
  content: string
  updated_at: string
  status: string
  source: string
  // AI-assisted review annotation (absent on pre-v32 backends and until the
  // optional reviewer runs; the UI treats missing and empty the same way).
  review_verdict?: string
  review_reason?: string
  review_source?: string
}

export interface PageEdge {
  page_id: number
  slug: string
  title: string
  kind: string
  relation: string
  inbound: boolean
}

export interface WikiPendingPage {
  page: WikiPage
  source_note_ids: number[]
  out_links: PageEdge[]
  in_links: PageEdge[]
}

// --- Approved wiki browsing (ADR-0032) ---------------------------------------
// Shapes mirror internal/service.WikiPageSummary / WikiPageDetail.
//
// The summary carries no page body on purpose: the browse feed can hold a
// hundred rows, and shipping a hundred bodies with it would make the list
// cost as much as the pages it lists.

export interface WikiPageSummary {
  id: number
  slug: string
  title: string
  kind: string
  // 0 means a global page (ADR-0031): it speaks for no single project.
  project_id: number
  updated_at: string
  snippet: string
}

export interface WikiPageDetail extends WikiPageSummary {
  content: string
  // Always "approved" — the backend refuses to serve anything else, so the
  // browse surface can never become a second review surface.
  status: string
  source: string
  out_links: PageEdge[]
  in_links: PageEdge[]
  source_note_ids: number[]
}

export interface CompileJob {
  id: number
  project_id: number
  // 'compile' | 'lint' — one queue, two kernels (ADR-0016 待决 ①). The counters
  // below mean different things per kind, so a row must be labelled before it is
  // rendered: notes_done is "notes compiled" for one and "pages linted" for the other.
  kind: string
  requested_notes: number
  status: string
  notes_total: number
  notes_done: number
  pages_created: number
  pages_updated: number
  links_created: number
  attachments: number
  revision_todos: number
  rejected_ops: number
  // Lint jobs only: findings filed as todos. Always 0 for a compile job.
  findings: number
  stopped?: string
  note?: string
  // Either one of the backend's stable failure codes (db.CompileJobErr* — the
  // review page maps those to localized copy) or a wrapped Go error, which is
  // diagnostic text and stays verbatim.
  error?: string
  created_at: string
  started_at?: string
  finished_at?: string
}

// --- Concept merge (ADR-0019) -------------------------------------------------
// Shapes mirror internal/service.MergeCandidate{,Report} and internal/db.MergeResult.

/**
 * One pair of pages that look like the same concept twice. The direction is
 * PROVISIONAL (structural evidence only): the loser is the page that would be
 * absorbed, the winner the one whose row stays untouched.
 */
export interface MergeCandidate {
  winner_id: number
  winner_slug: string
  loser_id: number
  loser_slug: string
  score: number
  signals: string[]
  shared_notes: number
  project_id: number
}

export interface MergeCandidateReport {
  project_id: number
  pages: number
  pairs_scored: number
  pairs_possible: number
  candidates: MergeCandidate[]
  truncated: boolean
}

export interface WikiLinkSuggestion {
  slug: string
  title: string
  kind: string
  page_id: number
  matched: string
}

/** What an executed absorption actually moved. All-zero is how a replay of a
 *  finished merge shows itself. */
export interface MergeResult {
  loser_id: number
  loser_slug: string
  winner_id: number
  winner_slug: string
  edges_redirected: number
  edges_dropped: number
  notes_reattached: number
  loser_previous_status: string
}

// --- Community synthesis (ADR-0020) -------------------------------------------
// Mirrors internal/service.WikiCommunityReport. The structural half is free and
// always present; the generation half is zero when the consent gate is off, in
// which case llm_note says so and must be shown instead of the zeros.
export interface WikiCommunityReport {
  project_id: number
  approved_pages: number
  edges: number
  communities_found: number
  dropped_small: number
  dropped_large: number
  isolated: number
  rounds: number
  converged: boolean
  pages_created: number
  pages_updated: number
  documents_linked: number
  notes_attached: number
  revision_todos: number
  empty_bodies: number
  summarized_slugs: string[]
  skipped_by_budget: string[]
  outbound_bytes: number
  calls: number
  community_gate_off: boolean
  llm_note?: string
  elapsed_ms: number
  run_at: string
}

// --- Wiki page version snapshots (ADR-0021) -----------------------------------
// Mirrors internal/db.PageVersion: one frozen snapshot of a page's APPROVED
// content, written by a database trigger. Newest first, as returned.
export interface WikiPageVersion {
  id: number
  page_id: number
  title: string
  content: string
  kind: string
  source: string
  created_at: string
}

// --- Update check -------------------------------------------------------------
// Mirrors internal/service.UpdateInfo: the verdict of one GitHub Releases
// check. The app downloads the bundle and verifies its digest, but it never
// replaces its own binary — the verified file is handed to the OS installer.

// One downloadable file attached to a release.
export interface UpdateAsset {
  name: string
  url: string
  size: number
  // digest is the digest the release API publishes for this asset, in
  // "sha256:<hex>" form. Empty when the release carries none.
  digest: string
}

export interface UpdateInfo {
  // current is the running build's version.
  current: string
  // latest is the newest published tag, without the "v" prefix.
  latest: string
  // has_update is true when latest is a higher semver than current.
  has_update: boolean
  // release_url is the human-facing release page.
  release_url: string
  // published_at is the release timestamp (RFC 3339).
  published_at: string
  // notes is the release body, truncated by the backend.
  notes: string
  // assets are the release's app bundles (MCP server / plugin archives excluded).
  assets: UpdateAsset[]
  // download_url / download_name point at the bundle built for this platform.
  // Empty when the release ships none for it — the UI falls back to the page.
  download_url: string
  download_name: string
  // download_sha256 is the digest the release published for that bundle.
  download_sha256: string
  // download_size is the bundle's size in bytes, 0 when unknown.
  download_size: number
}

/**
 * Mirrors internal/service.DownloadState: the progress of the in-app update
 * download.
 */
/**
 * Mirrors internal/service.ComponentUpdate: one row of the component update
 * table (MCP server, capture CLI, headless server, IDE plugins).
 */
export interface ComponentUpdate {
  id: string
  name: string
  installed: string
  build_tag: string
  latest: string
  outdated: boolean
  missing: boolean
  path: string
  method: string
  command: string
  hint: string
}

/** Mirrors internal/service.ComponentUpdateResult. */
export interface ComponentUpdateResult {
  command: string
  output: string
}

export type DownloadPhase =
  /** No download has started. */
  | 'idle'
  /** Bytes are moving. */
  | 'running'
  /** The file is complete and its digest is being checked. */
  | 'verifying'
  /** The file is downloaded and its digest matched. */
  | 'done'
  /** The download or the verification failed. */
  | 'failed'
  /** The user canceled the download. */
  | 'canceled'

export interface DownloadState {
  phase: DownloadPhase
  /** The release tag this download belongs to. */
  version: string
  /** The bundle's file name. */
  file_name: string
  /** Bytes written so far. */
  downloaded: number
  /** Expected size in bytes, 0 when unknown. */
  total: number
  /** Smoothed transfer rate in bytes per second. */
  speed: number
  /** ETA in seconds, -1 when it cannot be estimated. */
  remaining_seconds: number
  /** The local file path, set once the download completes. */
  path: string
  /** The failure reason when phase is 'failed'. */
  error: string
  /** Whether the digest matched the one the release published. */
  checksum_verified: boolean
  /** Whether the mounted installer disk image has been unmounted. */
  installer_ejected: boolean
}

/**
 * Where this build is installed and where update bundles are written.
 *
 * Mirrors internal/service.InstallInfo.
 */
export interface InstallInfo {
  /** The running build's version. */
  version: string
  /** The OS this build runs on ("darwin" / "windows" / "linux"). */
  platform: string
  /** The application bundle this build runs from. */
  install_path: string
  /** The running binary itself. */
  executable_path: string
  /** The folder update bundles are written to. */
  download_dir: string
}

/**
 * Why a candidate off-disk backup directory is (not) usable (ADR-0025 L3).
 *
 * The reason travels as a CODE rather than a sentence: the backend does not
 * know the user's language, and a Chinese sentence in the payload would put
 * Chinese into the English UI. The settings page maps each code to its own
 * translation.
 */
export type BackupCopyTargetCode =
  /** The target works. SameDevice may still be true (see the advice below). */
  | ''
  /** No off-disk target is configured — the feature is off, which is its default. */
  | 'not_configured'
  /** A relative path would resolve against the process working directory. */
  | 'relative_path'
  /** The path exists but is a file, not a directory. */
  | 'not_a_directory'
  /** The directory exists and cannot be written to. */
  | 'unwritable'
  /** No existing parent directory could be found. */
  | 'no_ancestor'
  /** The nearest existing parent cannot be written to, so it could never be created. */
  | 'ancestor_unwritable'
  /** The path could not be inspected at all. */
  | 'stat_failed'
  /** The target sits on the same disk as the live database. */
  | 'same_device'

/**
 * What the backend can tell about a candidate off-disk backup directory.
 *
 * The fields exist so the UI can say something specific instead of a generic
 * "invalid path": a directory that does not exist yet, a directory the user
 * cannot write to, and a directory that turns out to sit on the same disk as
 * the live database are three different problems with three different fixes.
 */
export interface BackupCopyTargetReport {
  /** The inspected path (empty when nothing is configured). */
  path: string
  /** The directory already exists. */
  exists: boolean
  /** A copy could be written here (or the directory could be created). */
  writable: boolean
  /** The target is on the same disk as the live database. */
  same_device: boolean
  /** The platform could determine the device ids at all (false on Windows). */
  device_known: boolean
  /** The machine-readable reason, if any. */
  code: BackupCopyTargetCode
  /** The copy CANNOT work (a relative path, an unwritable directory). */
  blocking: boolean
}

/**
 * The machine-readable reason a client registration was refused.
 *
 * The backend does not know the user's language, so a refusal travels as a
 * code and the UI turns it into a sentence (see ActionsTab). Empty means the
 * registration ran.
 */
export type AgentSetupCode =
  | ''
  /** No client was selected — deliberately not "register all of them". */
  | 'no_client'
  /** One of the requested client names does not exist. */
  | 'bad_client'
  /** No project carries that id. */
  | 'project_not_found'
  /** The synthetic "未分类" project has no directory to write into. */
  | 'virtual_project'
  /** The project is a scan-time container (is_auto_grouped). */
  | 'auto_grouped_project'
  /** The project's root path is not a directory on disk. */
  | 'missing_directory'
  /** cinder-mcp is not installed on this machine. */
  | 'binary_missing'

/** What happened to one file the registration touched. */
export interface AgentFileResult {
  /**
   * The client the file belongs to ('claude', 'cursor', 'vscode', 'windsurf').
   * Empty for the instruction files of ADR-0043: AGENTS.md is read by every
   * agent, so naming one client would misreport what the file is for.
   */
  client: string
  /** The absolute path of the file. */
  path: string
  /** 'created' | 'updated' | 'unchanged' | 'failed'. */
  status: 'created' | 'updated' | 'unchanged' | 'failed'
  /** The detail a status cannot carry: the backup path, or the failure reason. */
  note?: string
}

/**
 * What one registration attempt did, or why it did not.
 *
 * A refusal is a code, not an error: "that project is a container" is an
 * answer the UI can render, and it must not look like a crash.
 */
export interface AgentSetupReport {
  /** The machine-readable reason the setup was refused; empty when it ran. */
  code: AgentSetupCode
  /** Nothing was written. */
  blocking: boolean
  /** The cinder-mcp path that was registered. */
  binary: string
  /** One entry per client config file. */
  files: AgentFileResult[]
  /** The installed SessionEnd hook script, when the hook was asked for. */
  hook?: AgentFileResult
  /** The installed SessionStart brief hook script (ADR-0066), when asked for. */
  brief_hook?: AgentFileResult
  /** The .claude/settings.json entry pointing at the hooks. */
  hook_settings?: AgentFileResult
  /**
   * The project instruction files that received the managed repotory block
   * (ADR-0043), one entry per file. Undefined when not requested.
   */
  instructions?: AgentFileResult[]
  /**
   * The claude_session_capture gate state AFTER this call, reported only when
   * the request asked to enable it. true = the hook's zero-credit primary
   * path can run; false = the write did not land (a warning accompanies it).
   */
  capture_enabled?: boolean
  /** Per-file failures; a half-succeeded registration is reported, not hidden. */
  warnings?: string[]
}

/**
 * Whether one project's directory carries the managed repotory block in
 * AGENTS.md/CLAUDE.md — the collected-project checklist (ADR-0054 follow-up).
 *
 * - "ok": at least one instruction file carries the block
 * - "no_block": an instruction file exists but none carries the block
 * - "missing": no instruction file at all
 * - "skipped": a container / the synthetic default row — the question does
 *   not apply, and the UI must not nag
 */
export type AgentInstructionsState = 'ok' | 'no_block' | 'missing' | 'skipped'

export interface AgentInstructionsStatus {
  state: AgentInstructionsState
  /** Instruction files that exist on disk (e.g. ["AGENTS.md"]). */
  files: string[]
  /** Standard names with no file on disk (e.g. ["CLAUDE.md"]). */
  missing: string[]
}

/**
 * Result of a one-shot refresh across every collected project (ADR-0081).
 * Counts are mutually exclusive: total == written + unchanged + skipped + failed.
 */
export interface AgentInstructionsRefreshReport {
  total: number
  written: number
  unchanged: number
  skipped: number
  failed: number
}

// --- incremental code review (ADR-0053) -------------------------------------

/** Severity of one finding. Strings, not numbers: they are stored verbatim. */
export type ReviewSeverity = 'high' | 'medium' | 'low'

/**
 * How much of a finding is established.
 *
 * `confirmed` means the problem is established (a deterministic rule with no
 * false-positive boundary, or a model that agreed); `unverified` means a rule
 * fired but the pattern has a legitimate reading and nothing has checked it
 * yet; `dismissed` means the model said the claim does not hold here and the
 * row is kept anyway so a wrong dismissal can be spotted later.
 */
export type ReviewVerdict = 'confirmed' | 'unverified' | 'dismissed'

export interface ReviewRun {
  id: number
  /** The day being reviewed (YYYY-MM-DD), not the day the job ran. */
  run_date: string
  scope: string
  status: 'running' | 'done' | 'failed'
  started_at: string
  finished_at?: string
  repos: number
  commits: number
  files: number
  candidates: number
  findings: number
  /** Files over the diff budget, and repositories that could not be read. */
  skipped: number
  /** Model calls this run cost; 0 for a rules-only run. */
  ai_calls: number
  error?: string
}

export interface ReviewFinding {
  id: number
  run_id: number
  repo_path: string
  commit_sha?: string
  file_path: string
  /** 1-based line in the new file; 0 for a file-level finding. */
  line: number
  rule: string
  severity: ReviewSeverity
  verdict: ReviewVerdict
  /** The changed line(s) plus context, with '>' marking the hit. */
  evidence?: string
  message: string
  suggestion?: string
}

/** One run and its findings. A missing run means "never reviewed". */
export interface ReviewSnapshot {
  run?: ReviewRun
  findings: ReviewFinding[]
}

export interface ReviewConfig {
  enabled: boolean
  /** Local wall-clock time of the daily run, "HH:MM". */
  at: string
  /** `collected` or `project:<id>,<id>`. */
  scope: string
  ai: boolean
  notify: 'high' | 'all' | 'off'
  max_diff_lines: number
  /** Per-rule switches, keyed by rule id. */
  rules: Record<string, boolean>
}

/** What a review run reports back. `findings` are the stored rows. */
export interface ReviewResult {
  run: ReviewRun
  /** Candidates in rule order, before storage. */
  findings?: ReviewFinding[]
  /** The persisted rows (absent on a dry run). */
  stored?: ReviewFinding[]
  dry_run: boolean
  already_done?: boolean
}

/** Read-only data-integrity report (twin of `repotory_integrity`). */
export interface IntegrityCheck {
  name: string
  title: string
  status: 'pass' | 'warn' | 'fail' | 'error'
  detail: string
  metrics?: Record<string, number>
  offenders?: number[]
  error?: string
}

export interface IntegrityReport {
  checks: IntegrityCheck[]
  total: number
  passed: number
  warned: number
  failed: number
  errored: number
  score: number
  verdict: string
}

/** Metadata for one imported skill package; assets live on disk, not in SQLite. */
export interface SkillRecord {
  name: string
  description: string
  version: string
  sha256: string
  enabled: boolean
  allow_scripts: boolean
  source?: string
  source_path?: string
  created_at: string
  updated_at: string
  last_used_at: string
}

/** A skill package discovered in another agent's local skills directory. */
export interface LocalSkillCandidate {
  name: string
  description: string
  version: string
  source: string
  source_path: string
  installed: boolean
}

/** Optional scheduled cleanup policy for unused skill packages (default OFF). */
export interface SkillCleanupPolicy {
  enabled: boolean
  idle_days: number
  only_disabled: boolean
  interval_hours: number
  whitelist: string[]
}

/** One skill matching a cleanup preview. */
export interface SkillCleanupCandidate {
  name: string
  description: string
  enabled: boolean
  allow_scripts: boolean
  last_used_at: string
  created_at: string
  idle_days: number
  reason: string
}

/** Result of moving skills to the local trash directory. */
export interface SkillCleanupResult {
  cleaned: string[]
  trash_dir: string
  failed: Record<string, string>
}

/** Result of a bulk enable/disable/revoke/cleanup action. */
export interface SkillBulkResult {
  succeeded: string[]
  failed: Record<string, string>
  cleaned?: string[]
  trash_dir?: string
}

/** One audited skill removal. */
export interface SkillCleanupLogRecord {
  id: number
  skill_name: string
  action: string
  reason: string
  trash_path: string
  created_at: string
}

/** Bounded result of one S2 restricted skill script execution. */
export interface SkillRunResult {
  skill: string
  script: string
  args: string[]
  exit_code: number
  stdout: string
  stderr: string
  duration_ms: number
  truncated: boolean
  timed_out: boolean
}

/** One audited skill script invocation. */
export interface SkillRunRecord {
  id: number
  skill: string
  script: string
  args: string
  exit_code: number
  output: string
  duration_ms: number
  source: string
  created_at: string
}

/** One approval card. plan_json holds the verbatim gate result the entry script produced. */
export interface SkillApprovalRecord {
  id: number
  skill: string
  title: string
  inputs_json: string
  plan_json: string
  plan_sha256: string
  status: 'pending' | 'approved' | 'rejected'
  decision_json: string
  report_dir: string
  created_at: string
  decided_at: string
}

/** Result of writing the four whitelisted review report files. */
export interface SkillReportResult {
  dir: string
  files: string[]
  manifest: string
}

/** Generic progress item for one approved approval card (S3 #11-#12). */
export interface SkillApprovalItem {
  approval_id: number
  item_key: string
  status: string
  detail: string
  payload_json: string
  updated_at: string
}

/** Append-only audit entry for one controlled external action attempt. */
export interface SkillExternalAudit {
  id: number
  approval_id: number
  provider: string
  item_key: string
  action: string
  target: string
  status: string
  detail: string
  created_at: string
}

/** Resume summary derived from persisted per-item progress. */
export interface SkillResumeSummary {
  approval_id: number
  total: number
  reviewed: number
  remaining: Array<{
    item_key: string
    target: string
    review_status: string
    commit_sha: string
    note: string
  }>
  blocked: string[]
}
