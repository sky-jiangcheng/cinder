import { Link, useNavigate, useNavigationType, useSearchParams } from 'react-router-dom'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import DOMPurify from 'dompurify'
import KnowledgeCard from './knowledge/KnowledgeCard'
import KnowledgeOrganize from './knowledge/KnowledgeOrganize'
import ErrorBanner from '../components/ErrorBanner'
import Icon from '../components/Icon'
import PageShell from '../components/PageShell'
import TabStrip, { type TabItem } from '../components/TabStrip'
import { useKnowledgePage } from '../hooks/useKnowledgePage'
import WikiPagesView from './Wiki'
import HandoffTimelineBody from '../components/HandoffTimeline'
import SessionLogTimelineBody from '../components/SessionLogTimeline'
import NoteDelegate from '../components/notes/NoteDelegate'
import { getConfig, getNoteInsights, getProjects, type Project } from '../api/client'
import { useApiData } from '../hooks/useApiData'
import s from './Knowledge.module.css'

// The knowledge tab: ONE object, two states (ADR-0038 decision 4).
//
// The two views are the raw material (notes — writable, filterable) and the
// finished product (approved pages — read only, ADR-0032). They used to be
// two top-level tabs with near-identical skeletons, which made the user
// decide "which one do I want?" before knowing what either one held, and
// left the two surfaces uneven (the pages had a project scope, the notes
// did not — even though the notes search was cross-project all along).
//
// So the tab owns the SKELETON — one search field, one project scope, one
// result count, one loading/error/empty treatment — and the two bodies own
// only what actually differs: the notes body is a grid with filters and
// write actions, the pages body is a read-only list.
//
// The skeleton holds the state (view / query / scope), keeps it in the URL
// (so a view is shareable and the back button walks it) and hands it down.
// The bodies report back what they have: how many rows, whether they failed,
// and how to retry — the skeleton draws those, so both views count and fail
// the same way.
//
// One level deeper, the notes drawer has TWO views of its own (ADR-0039
// decision 3): the note list, and the organize workbench that files the
// notes that landed in a placeholder bucket. The workbench used to sit at the
// very bottom of a ~10,000px page, reachable only through a "待整理 14" jump
// button — a control that exists only because the thing it points at is
// somewhere else. It is a tab now, and the jump button is gone.

// 预留钩子类：`knowledge`、`knowledge-section`、`large` —— 目前全站没有对应样式定义（P35 复核确认），
// 保留在 markup 里作为将来挂样式的锚点，删留都不影响行为。

type KnowledgeView = 'notes' | 'pages' | 'handoffs' | 'logs'

/**
 * The notes drawer's own two views (ADR-0039 decision 3): the list itself,
 * and the organize workbench. This is a level IN, not a level OUT — the outer
 * "笔记 / 知识页" switch stays a segmented control (ADR-0038 decision 4),
 * because that one says "same object, two faces", while this one says "two
 * places".
 */
type KnowledgeSub = 'notes' | 'organize'

/** The deep-link surface: ?view= / ?q= / ?project= are shareable. */
function readView(raw: string | null): KnowledgeView {
  return raw === 'pages' ? 'pages' : raw === 'handoffs' ? 'handoffs' : raw === 'logs' ? 'logs' : 'notes'
}

/**
 * ?sub= names the notes drawer's inner view. Only "organize" is a real
 * value; everything else (missing, unknown) means "all notes".
 */
function readSub(raw: string | null): KnowledgeSub {
  return raw === 'organize' ? 'organize' : 'notes'
}

// Stable no-op so a hidden body's report callbacks keep a fixed identity.
const noop = () => {}

// How many tag chips the filter row shows before the toggle. Thirty-odd chips
// used to push the note grid itself below the fold on a 1280×800 window — the
// cloud is a filter, not the content, so it previews and expands on demand.
const TAG_PREVIEW = 8

/**
 * The search params for a given state. The view is left out when it is the
 * default, so the common URL stays short ("/knowledge") while a shared
 * pages view says what it is ("/knowledge?view=pages").
 */
function buildParams(
  view: KnowledgeView,
  sub: KnowledgeSub,
  query: string,
  scope: number,
): Record<string, string> {
  const next: Record<string, string> = {}
  // The view is left out when the drawer is on its plain list, so the common
  // URL stays short ("/knowledge"). Once the inner tab is named, the URL says
  // both: a shared "?sub=organize" link has to keep saying that it is the
  // notes drawer, and it has to survive the round trip unchanged.
  if (view !== 'notes' || sub !== 'notes') next.view = view
  if (sub !== 'notes') next.sub = sub
  const q = query.trim()
  if (q) next.q = q
  if (scope) next.project = String(scope)
  return next
}

export default function Knowledge() {
  const { t } = useTranslation()
  const [searchParams, setSearchParams] = useSearchParams()

  const urlView = readView(searchParams.get('view'))
  const urlSub = readSub(searchParams.get('sub'))
  const urlQuery = searchParams.get('q') ?? ''
  const urlScope = Number(searchParams.get('project') ?? '0') || 0

  const [view, setView] = useState<KnowledgeView>(urlView)
  const [sub, setSub] = useState<KnowledgeSub>(urlSub)
  const [query, setQuery] = useState(urlQuery)
  const [scope, setScope] = useState(urlScope)
  const [projects, setProjects] = useState<Project[]>([])
  // null = config not loaded (or unreadable): the status pill stays hidden
  // rather than claiming a state it does not know.
  const [semanticOn, setSemanticOn] = useState<boolean | null>(null)

  // What WE put into the URL. react-router may render an intermediate
  // location while our own write is in flight, and adopting that as an
  // external change would wipe the tail of what the user just typed.
  const written = useRef({ v: urlView, q: urlQuery, p: urlScope, s: urlSub })
  // The single URL writer below PUSHes only when a view/sub switch set this.
  const pushNext = useRef(false)
  // Only a history navigation (back / forward) may overwrite the local state;
  // our own PUSH/REPLACE writes must not.
  const navType = useNavigationType()

  useEffect(() => {
    if (navType !== 'POP') return
    if (urlView !== written.current.v) setView(urlView)
    if (urlQuery !== written.current.q) setQuery(urlQuery)
    if (urlScope !== written.current.p) setScope(urlScope)
    if (urlSub !== written.current.s) setSub(urlSub)
  }, [navType, urlView, urlQuery, urlScope, urlSub])

  // The project list is fetched ONCE, here: the scope dropdown belongs to
  // the skeleton, and the notes body reuses this list instead of asking for
  // a second copy (the hook takes it as an option).
  useEffect(() => {
    let cancelled = false
    getProjects()
      .then(ps => { if (!cancelled) setProjects(ps) })
      .catch(() => { /* the scope degrades to "all projects" */ })
    return () => { cancelled = true }
  }, [])

  useEffect(() => {
    let cancelled = false
    getConfig()
      .then(c => { if (!cancelled) setSemanticOn(c.config.semantic_search === '1') })
      .catch(() => { /* the status pill degrades to hidden */ })
    return () => { cancelled = true }
  }, [])

  // The one URL writer: a keystroke or scope change REPLACEs, a view/sub
  // switch PUSHes. Writing here only keeps the two paths from double-writing.
  useEffect(() => {
    const q = query.trim()
    written.current = { v: view, q, p: scope, s: sub }
    const replace = !pushNext.current
    pushNext.current = false
    setSearchParams(buildParams(view, sub, q, scope), { replace })
  }, [view, sub, query, scope, setSearchParams])

  // What the body underneath reports: the count the shared count bar shows,
  // the failure the shared error banner shows, and whether it is still
  // loading. The skeleton draws all three, so both views look the same.
  const [count, setCount] = useState(0)
  const [countKey, setCountKey] = useState('knowledge.resultCountGeneric')
  const [bodyError, setBodyError] = useState('')
  const [bodyLoading, setBodyLoading] = useState(false)
  const retryRef = useRef<(() => void) | null>(null)

  const handleCount = useCallback((n: number, key: string) => {
    setCount(n)
    setCountKey(key)
  }, [])
  const handleError = useCallback((message: string, retry: () => void) => {
    retryRef.current = retry
    setBodyError(message)
  }, [])
  const handleLoading = useCallback((loading: boolean) => { setBodyLoading(loading) }, [])

  // The backlog the organize workbench has to offer, reported up by
  // KnowledgeOrganize. It lives in the skeleton because the TAB is what shows
  // it: the strip is the skeleton's, and "待整理 14" on the tab is the only
  // thing that makes the backlog visible from the first screen — the whole
  // point of lifting it out of the bottom of the page.
  const [pendingOrganize, setPendingOrganize] = useState(0)

  const switchView = useCallback((next: KnowledgeView) => {
    if (next === view) return
    setView(next)
    setSub('notes')
    pushNext.current = true
    // The old body's count / failure belong to the old body.
    setCount(0)
    setBodyError('')
    setBodyLoading(true)
  }, [view])

  // Switching the notes drawer's inner view is a navigation step, not a
  // keystroke: PUSH, so the back button walks back through it — the same
  // reason the outer view switch pushes.
  const switchSub = useCallback((next: KnowledgeSub) => {
    if (next === sub) return
    setSub(next)
    pushNext.current = true
  }, [sub])

  // The two tabs of the notes drawer. The organize tab only takes up room
  // when there is something to file (the same "no backlog, no entry" rule the
  // organize section itself follows) — but a deep link keeps it alive even
  // before the count arrives, and it stays alive while the user is standing
  // on it and files the last note, so the tab never vanishes from under the
  // cursor.
  const organizeVisible = pendingOrganize > 0 || sub === 'organize'
  const subItems: TabItem[] = [
    { key: 'notes', label: t('knowledge.subTabNotes', { defaultValue: '全部笔记' }) },
    ...(organizeVisible
      ? [{
          key: 'organize',
          label: t('knowledge.subTabOrganize', { defaultValue: '待整理' }),
          count: pendingOrganize,
        }]
      : []),
  ]

  return (
    <PageShell
      header={
        <>
          {/* The nav bar already names this section ("知识"), so repeating it as a
              page title is pure duplication. The h1 stays for screen readers and
              for the document outline, but visually the page now opens on its
              actual content: the view switch and the search field. */}
          <h1 className="visually-hidden">{t('knowledge.hubTitle', { defaultValue: '知识' })}</h1>

          <div className={s.toolbar}>
            {/* One object, two states: a segmented control says "same thing,
                two faces", where two tabs would say "two places". */}
            <div className={s.viewSwitch} role="group" aria-label={t('knowledge.viewLabel', { defaultValue: '视图' })}>
              <button
                type="button"
                className={`${s.viewTab} ${view === 'notes' ? s.viewTabActive : ''}`}
                aria-pressed={view === 'notes'}
                data-view="notes"
                onClick={() => switchView('notes')}
              >
                {t('knowledge.viewNotes', { defaultValue: '笔记' })}
              </button>
              <button
                type="button"
                className={`${s.viewTab} ${view === 'pages' ? s.viewTabActive : ''}`}
                aria-pressed={view === 'pages'}
                data-view="pages"
                onClick={() => switchView('pages')}
              >
                {t('knowledge.viewPages', { defaultValue: '知识页' })}
              </button>
              <button
                type="button"
                className={`${s.viewTab} ${view === 'handoffs' ? s.viewTabActive : ''}`}
                aria-pressed={view === 'handoffs'}
                data-view="handoffs"
                onClick={() => switchView('handoffs')}
              >
                {t('knowledge.viewHandoffs', { defaultValue: 'Handoff 时间轴' })}
              </button>
              <button
                type="button"
                className={`${s.viewTab} ${view === 'logs' ? s.viewTabActive : ''}`}
                aria-pressed={view === 'logs'}
                data-view="logs"
                onClick={() => switchView('logs')}
              >
                {t('knowledge.viewSessions', { defaultValue: '会话' })}
              </button>
            </div>

            {/* One field, two views — but the placeholder says what is actually
                being searched. "搜索笔记与待办…" would be a lie in the pages
                view, which retrieves approved pages. */}
            <div className={s.search} role="search" aria-label={view === 'pages' ? t('wiki.searchAria') : t('knowledge.searchAria')}>
              <Icon name="search" size={15} className={s.searchIcon} />
              <input
                type="search"
                value={query}
                onChange={e => setQuery(e.target.value)}
                placeholder={view === 'handoffs'
                  ? t('knowledge.timelineSearchPlaceholder', { defaultValue: '搜索 Handoff…' })
                  : view === 'logs'
                    ? t('knowledge.sessionSearchPlaceholder', { defaultValue: '搜索会话日志…' })
                    : view === 'pages'
                      ? t('wiki.searchPlaceholder')
                      : t('knowledge.searchPlaceholder')}
                aria-label={view === 'pages' ? t('wiki.searchAria') : t('knowledge.searchAria')}
                className={s.searchInput}
                autoFocus
              />
              {/* The native webkit × cannot be given a gap: the engine keeps the
                  text flush against it and at 16px padding the two overlapped.
                  A button we own can sit in a reserved gutter, and it looks the
                  same on Windows and Linux, where the native one does not. */}
              {query && (
                <button
                  type="button"
                  className={s.searchClear}
                  onClick={() => setQuery('')}
                  aria-label={t('knowledge.clearSearch', { defaultValue: '清除搜索' })}
                  title={t('knowledge.clearSearch', { defaultValue: '清除搜索' })}
                >
                  <Icon name="close" size={13} />
                </button>
              )}
            </div>

            {/* ADR-0072: the semantic switch lives deep in settings, so the
                search field itself says whether vector recall is active —
                otherwise "why did this match?" has no visible answer. */}
            {view === 'notes' && semanticOn !== null && (
              <span className={s.semanticState} title={t('knowledge.semanticStateHint')}>
                {semanticOn ? t('knowledge.semanticOn') : t('knowledge.semanticOff')}
              </span>
            )}

            {/* The scope selector used to live only on the pages view, even
                though the notes search was cross-project all along — the uneven
                pair was the clearest sign that these were one thing split in
                two. Now both views narrow by the same scope. */}
            <label className={s.scope}>
              <span className={s.scopeLabel}>{t('knowledge.scopeLabel', { defaultValue: '作用域' })}</span>
              <select
                className={s.select}
                value={scope}
                onChange={e => setScope(Number(e.target.value))}
              >
                <option value={0}>{t('knowledge.scopeAll', { defaultValue: '全部项目' })}</option>
                {projects.map(p => <option key={p.id} value={p.id}>{p.name}</option>)}
              </select>
            </label>
          </div>

          {/* The notes drawer's own two views (ADR-0039 decision 3). This is a
              level IN, not a level OUT: the segmented control above is the
              knowledge base's two drawers ("one object, two faces"), this strip
              is the notes drawer's two workbenches ("two places"). Different
              shapes — a pill switcher and an underlined tab strip — so the two
              levels never read as one control.

              It sits directly under the toolbar, above the body: the strip is
              chrome, and chrome that moves down while the body loads reads as
              "the page shifted under me". Being chrome, it belongs to the
              pinned header — so the scrolling region starts under it. */}
          {view === 'notes' && (
            <TabStrip
              items={subItems}
              active={sub}
              onChange={key => switchSub(key === 'organize' ? 'organize' : 'notes')}
              ariaLabel={t('knowledge.subTablistLabel', { defaultValue: '笔记视图' })}
              idPrefix="knowledge-notes"
              className={s.subTabs}
            />
          )}
        </>
      }
    >
      {bodyError ? (
        <ErrorBanner message={bodyError} onRetry={() => retryRef.current?.()} />
      ) : bodyLoading ? (
        <div className={s.loading} aria-hidden>
          <div className="skeleton skeleton-text" style={{ height: 56 }} />
          <div className="skeleton skeleton-text" style={{ height: 56 }} />
          <div className="skeleton skeleton-text" style={{ height: 56 }} />
        </div>
      ) : null}

      {/* The count bar belongs to the read-only views (pages / handoffs). The
          notes view draws its own, paired with the write actions — see
          NotesBody. A live query steps aside here for the same reason it does
          there: the hits list states its own count in its heading, and the bar
          used to show "0 条笔记" above a list of 32 results while it waited. */}
      {view !== 'notes' && !query.trim() && (
        <div className={s.resultCount} aria-live="polite">
          {t(countKey, { count })}
        </div>
      )}

      {/* Both bodies stay mounted so switching never refetches or drops the
          other body's filters; only the visible one reports to the skeleton. */}
      {/* The notes body draws its own count now (next to its verbs), so it no
          longer reports upward — a number it renders itself must not also be a
          parent state update, or every filter change would re-render the whole
          tab to repaint a count that already moved. */}
      <div hidden={view !== 'notes'}>
        <NotesBody
          sub={sub}
          query={query}
          scope={scope}
          projects={projects}
          onPendingOrganize={setPendingOrganize}
          onCount={noop}
          onError={view === 'notes' ? handleError : noop}
          onLoading={view === 'notes' ? handleLoading : noop}
        />
      </div>
      <div hidden={view !== 'pages'}>
        <WikiPagesView
          query={query}
          scope={scope}
          projects={projects}
          onCount={view === 'pages' ? handleCount : noop}
          onError={view === 'pages' ? handleError : noop}
          onLoading={view === 'pages' ? handleLoading : noop}
        />
      </div>
      <div hidden={view !== 'handoffs'}>
        <HandoffTimelineBody
          scope={scope}
          query={query}
          projects={projects}
          onCount={view === 'handoffs' ? handleCount : noop}
          onError={view === 'handoffs' ? handleError : noop}
          onLoading={view === 'handoffs' ? handleLoading : noop}
        />
      </div>
      <div hidden={view !== 'logs'}>
        <SessionLogTimelineBody
          scope={scope}
          query={query}
          projects={projects}
          onCount={view === 'logs' ? handleCount : noop}
          onError={view === 'logs' ? handleError : noop}
          onLoading={view === 'logs' ? handleLoading : noop}
        />
      </div>
    </PageShell>
  )
}

// The notes body: a grid of notes with filters, plus the write actions
// (create / import / file). It is the only writable half of the tab.
//
// It carries TWO panels (ADR-0039 decision 3): the note list, and the
// organize workbench that files the notes waiting in a placeholder bucket.
// The body stays mounted across the switch — the picker's open state and the
// loaded notes survive a round trip — while the panels take turns being
// visible.
function NotesBody({
  sub,
  query,
  scope,
  projects,
  onPendingOrganize,
  onCount,
  onError,
  onLoading,
}: {
  sub: KnowledgeSub
  query: string
  scope: number
  projects: Project[]
  onPendingOrganize: (count: number) => void
  onCount: (count: number, countKey: string) => void
  onError: (message: string, retry: () => void) => void
  onLoading: (loading: boolean) => void
}) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const {
    notes, tags, loading, error, hits, searchError, searching, kindFilter, activeTag,
    activeTopic, pinnedOnly, importing, message, newNotePicker, exportingId,
    filtered, projectNames, topicCounts,
    setKindFilter, setActiveTag, setActiveTopic, setPinnedOnly, setNewNotePicker,
    setQuery, handlePin, handleExport, handleImport, fetchAll, flashMessage,
  } = useKnowledgePage({ projects, scopeProjectId: scope })

  // The AI layer for the grid: cached summaries + related notes across the
  // whole knowledge base (project 0). One fetch serves every card, and a
  // scope change re-reads the same cache rather than re-summarizing anything.
  const insightState = useApiData(() => getNoteInsights(0), [], { cacheKey: 'note-insights:global' })
  const insights = useMemo(
    () => new Map((insightState.data ?? []).map(i => [i.note_id, i] as const)),
    [insightState.data],
  )
  // How much of the library already carries a summary — the delegation strip
  // prints it next to the button so "0/179" is visible before the click.
  const summarizedCount = useMemo(
    () => notes.filter(n => insights.get(n.id)?.summary).length,
    [notes, insights],
  )

  // ADR-0072 provenance transparency: recall badges say WHICH arm surfaced
  // each hit (the home assistant already shows them; this surface used to
  // hide them), and the source chips filter notes by where they came from
  // (ADR-0022 pending item 2).
  const [sourceFilter, setSourceFilter] = useState('')
  // The tag cloud is previewed, not printed in full; the toggle is per visit.
  const [tagsExpanded, setTagsExpanded] = useState(false)
  // The notes view this body renders, as a URL — used as `state.from` on a
  // note hit so the note's detail page can return to THIS search result set
  // (query and project scope intact) rather than to a bare list (ADR-0078).
  const backToNotes = `/knowledge?view=notes${query ? `&q=${encodeURIComponent(query)}` : ''}${scope ? `&project=${scope}` : ''}`

  const recallLabel = (ch: string) =>
    ch === 'semantic' ? t('home.sourceSemantic')
      : ch === 'temporal' ? t('home.sourceTemporal')
        : t('home.sourceFts')
  const sourceTypesPresent = useMemo(
    () => hits
      ? [...new Set(hits.filter(h => h.type === 'note' && h.source_type).map(h => h.source_type as string))]
      : [],
    [hits],
  )
  // A filter whose bucket vanished from the new result set degrades to "all"
  // at render time — no effect, no cascading re-render.
  const activeSourceFilter = sourceTypesPresent.includes(sourceFilter) ? sourceFilter : ''
  const shownHits = hits === null ? []
    : activeSourceFilter ? hits.filter(h => h.type === 'note' && h.source_type === activeSourceFilter)
      : hits

  // The query is the skeleton's (one field for both views); the hook's
  // search follows it. The hook keeps its own copy so that it still owns
  // "what is being searched for" — but the field the user types in is the
  // one that decides.
  useEffect(() => { setQuery(query) }, [query, setQuery])

  // The count is the skeleton's count bar's business: the body reports what
  // it has, the skeleton draws it in one place for both views. In search
  // mode the hits list carries its own count in its heading, so the shared
  // bar stays out of the way.
  const count = hits !== null ? 0 : filtered.length
  useEffect(() => { onCount(count, 'knowledge.resultCount') }, [count, onCount])

  const retry = useCallback(() => { void fetchAll() }, [fetchAll])
  useEffect(() => { onError(error, retry) }, [error, retry, onError])
  useEffect(() => { onLoading(loading) }, [loading, onLoading])

  const handleQuickCreate = () => {
    if (projectNames.length === 0) {
      flashMessage(t('knowledge.noProjectsMsg', { defaultValue: 'No projects configured. Add one in Settings.' }), 4000)
      return
    }
    if (projectNames.length === 1) {
      navigate(`/project/${projectNames[0][1]}?newNote=1`)
      return
    }
    setNewNotePicker(v => !v)
  }

  const pickProject = (id: number) => {
    setNewNotePicker(false)
    navigate(`/project/${id}?newNote=1`)
  }

  // While the notes load the skeleton shows the shared loading block, and a
  // failure is the shared error banner — the body draws neither.

  return (
    <>
      {/* The note list and everything that belongs to it. While the organize
          workbench is open this panel is not rendered at all: one screen
          shows one workbench, and a list hidden behind a tab is a list
          nobody has to scroll past. */}
      {sub === 'notes' && (
        <div
          role="tabpanel"
          id="knowledge-notes-panel-notes"
          aria-labelledby="knowledge-notes-tab-notes"
        >
          {loading || error ? null : (
            <>
              {/* One line: what is in the list, and the two verbs that act on
                  it. These used to be two rows — "132 条笔记" alone, then the
                  buttons — which cost a full row of vertical space above the
                  fold to say a number and then repeat "these buttons are about
                  the notes". The count is the sentence, the buttons are its
                  verbs; they read as one bar.

                  In search mode the hits heading carries the count, so only
                  the verbs stay. */}
              <div className={s.countRow}>
                {hits === null && (
                  <span className={s.countText} aria-live="polite">
                    {t('knowledge.resultCount', { count })}
                  </span>
                )}
                <div className={`page-head-actions ${s.actions}`}>
                  <button className="btn btn-primary btn-sm" onClick={handleQuickCreate}>
                    {t('knowledge.quickCreate')}
                  </button>
                  <button className="btn btn-secondary btn-sm" onClick={handleImport} disabled={importing}>
                    {importing ? t('knowledge.importing') : t('knowledge.importClaude')}
                  </button>
                </div>
              </div>

              {newNotePicker && (
                <div className={s.newNotePicker}>
                  <div className={s.newNotePickerTitle}>{t('knowledge.selectProject')}</div>
                  <div className={s.newNotePickerList}>
                    {projectNames.map(([name, id]) => (
                      <button key={id} className={s.newNotePickerItem} onClick={() => pickProject(id)}>
                        <span className={s.hitProject}>{name}</span>
                      </button>
                    ))}
                  </div>
                </div>
              )}

              {message && <div className="message-banner">{message}</div>}

              {searchError ? (
                <p className="empty-hint">{t('common.loadFailed')}</p>
              ) : hits !== null ? (
                <div className="knowledge-section">
                  <div className="section-header">
                    <h2>{t('knowledge.searchResults')} ({shownHits.length})</h2>
                    {/* ADR-0077: the local index answered in milliseconds, so
                        this list is already usable; only the semantic arm is
                        still embedding. Saying so is the difference between
                        "still working" and "that is all there is". */}
                    {searching && (
                      <p className={s.searchingLine} role="status">{t('knowledge.refining')}</p>
                    )}
                  </div>
                  {hits.length === 0 ? (
                    <p className="empty-hint">{t('knowledge.noResults')}</p>
                  ) : (
                    <>
                      {sourceTypesPresent.length > 1 && (
                        <div className={s.sourceFilterRow} role="group" aria-label={t('knowledge.sourceFilterLabel')}>
                          <button
                            type="button"
                            className={`${s.sourceChip} ${activeSourceFilter === '' ? s.sourceChipActive : ''}`}
                            aria-pressed={activeSourceFilter === ''}
                            onClick={() => setSourceFilter('')}
                          >
                            {t('knowledge.sourceFilterAll')}
                          </button>
                          {sourceTypesPresent.map(st => (
                            <button
                              key={st}
                              type="button"
                              className={`${s.sourceChip} ${activeSourceFilter === st ? s.sourceChipActive : ''}`}
                              aria-pressed={activeSourceFilter === st}
                              onClick={() => setSourceFilter(st)}
                            >
                              {t(`settings.sourceTypes.${st}`, { defaultValue: st })}
                            </button>
                          ))}
                        </div>
                      )}
                      {shownHits.length === 0 ? (
                        <p className="empty-hint">{t('knowledge.noResults')}</p>
                      ) : (
                        <div className={s.hitList}>
                          {shownHits.map(h => (
                            <Link
                              key={`${h.type}-${h.id}`}
                              to={
                                h.type === 'note'
                                  /* A note hit opens the note itself (ADR-0078).
                                     A todo still lands on its project's todos tab
                                     — there is no per-todo route. */
                                  ? `/note/${h.id}`
                                  : `/project/${h.project_id}?tab=todos`
                              }
                              state={h.type === 'note' ? { from: backToNotes } : undefined}
                              className={s.hitItem}
                            >
                              <div className={s.hitHead}>
                                <span className={`${s.hitType} hit-type-${h.type}`}>{h.type === 'note' ? t('dashboard.noteType') : t('summaryBar.todos')}</span>
                                <span className={s.hitProject}>{h.project_name}</span>
                                {h.recall?.map(ch => (
                                  <span key={ch} className={s.hitRecall} title={t('home.recallSource', { source: recallLabel(ch) })}>
                                    {recallLabel(ch)}
                                  </span>
                                ))}
                                {h.type === 'note' && h.source_type && (
                                  <span className={s.hitSource}>{t(`settings.sourceTypes.${h.source_type}`, { defaultValue: h.source_type })}</span>
                                )}
                              </div>
                              <div className={s.hitTitle}>{h.title}</div>
                              <div className={s.hitSnippet} dangerouslySetInnerHTML={{ __html: DOMPurify.sanitize(h.snippet) }} />
                            </Link>
                          ))}
                        </div>
                      )}
                    </>
                  )}
                </div>
              ) : (
                <>
                  {/* "最近编辑" used to sit here as five chips above the grid:
                      the same notes, in the same order, as the first cards of
                      the grid right below it. It cost ~90px of the first
                      screen to repeat what was already visible, so the grid
                      itself is now the recency list. */}
                  <div className={s.filterBar}>
                  <div className={s.filters}>
                    <div className="filter-toggle">
                      <button className={`filter-btn ${kindFilter === 'all' ? 'active' : ''}`} onClick={() => setKindFilter('all')}>{t('knowledge.all')}</button>
                      <button className={`filter-btn ${kindFilter === 'knowledge' ? 'active' : ''}`} onClick={() => setKindFilter('knowledge')}>{t('knowledge.knowledge')}</button>
                      <button className={`filter-btn ${kindFilter === 'other' ? 'active' : ''}`} onClick={() => setKindFilter('other')}>{t('knowledge.other')}</button>
                    </div>
                    <button
                      className={`filter-btn ${pinnedOnly ? 'active pinned-active' : ''}`}
                      onClick={() => setPinnedOnly(v => !v)}
                      title={t('knowledge.pinnedOnly')}
                    >
                      <Icon name="pin" size={14} /> {t('knowledge.pinnedOnly')}
                      {/* No count here: it sits one line below in the result count, and
                          two live counters on screen disagree the moment a filter is
                          on. The chip says which filter; the count says how much. */}
                    </button>
                  </div>

                  {tags.length > 0 && (
                    <div className={s.tagChips}>
                      <button
                        className={`${s.tagChip} ${activeTag === null ? s.tagChipActive : ''}`}
                        onClick={() => setActiveTag(null)}
                      >
                        {t('knowledge.allTags')}
                      </button>
                      {(tagsExpanded ? tags : tags.slice(0, TAG_PREVIEW)).map(tg => (
                        <button
                          key={tg}
                          className={`${s.tagChip} ${activeTag === tg ? s.tagChipActive : ''}`}
                          onClick={() => setActiveTag(activeTag === tg ? null : tg)}
                        >
                          #{tg}
                        </button>
                      ))}
                      {/* The active tag stays visible even when it sits past the
                          preview cut, otherwise the filter that is shaping the
                          list below would have no chip to switch it off. */}
                      {activeTag !== null && !(tagsExpanded ? tags : tags.slice(0, TAG_PREVIEW)).includes(activeTag) && (
                        <button className={`${s.tagChip} ${s.tagChipActive}`} onClick={() => setActiveTag(null)}>
                          #{activeTag}
                        </button>
                      )}
                      {tags.length > TAG_PREVIEW && (
                        <button className={s.tagMore} onClick={() => setTagsExpanded(v => !v)}>
                          {tagsExpanded
                            ? t('knowledge.tagsLess')
                            : t('knowledge.tagsMore', { count: tags.length - TAG_PREVIEW })}
                        </button>
                      )}
                    </div>
                  )}

                  {/* The topic layer seen from the hub: one chip per subject that
                      actually has notes here, with its count. Clicking narrows the
                      list to that subject. */}
                  {topicCounts.length > 0 && (
                    <div className={s.tagChips}>
                      <button
                        className={`${s.tagChip} ${activeTopic === null ? s.tagChipActive : ''}`}
                        onClick={() => setActiveTopic(null)}
                      >
                        {t('knowledge.allTopics')}
                      </button>
                      {topicCounts.map(([name, count]) => (
                        <button
                          key={name}
                          className={`${s.tagChip} ${activeTopic === name ? s.tagChipActive : ''}`}
                          onClick={() => setActiveTopic(activeTopic === name ? null : name)}
                          title={t('knowledge.topicFilterHint', { name })}
                        >
                          {name} ({count})
                        </button>
                      ))}
                    </div>
                  )}
                  </div>

                  <div className="knowledge-section">
                    {filtered.length > 0 && (
                      <NoteDelegate
                        projectId={scope}
                        total={notes.length}
                        summarized={summarizedCount}
                        onGenerated={() => insightState.refetch()}
                      />
                    )}
                    {projectNames.length > 0 && (
                      <div className={s.projectJump}>
                        <span className={s.projectJumpLabel}>{t('knowledge.jumpProject')}</span>
                        {projectNames.slice(0, 8).map(([name, id]) => (
                          <Link key={id} to={`/project/${id}`} className={s.projectJumpItem} title={name}>{name}</Link>
                        ))}
                      </div>
                    )}

                    {filtered.length === 0 ? (
                      notes.length === 0 ? (
                        <div className="empty-state large">
                          <div className="empty-icon"><Icon name="file-text" size={32} /></div>
                          <h3>{t('knowledge.startBrain')}</h3>
                          <p>{t('knowledge.startBrainMsg')}</p>
                          <div className="empty-actions">
                            <button className="btn btn-primary" onClick={handleQuickCreate}>
                              {t('knowledge.createNote')}
                            </button>
                            <button className="btn btn-secondary" onClick={handleImport} disabled={importing}>
                              {importing ? t('knowledge.importing') : t('knowledge.importClaude')}
                            </button>
                          </div>
                        </div>
                      ) : (
                        <div className="empty-state small">
                          <div className="empty-icon"><Icon name="search" size={32} /></div>
                          <h3>{t('knowledge.noMatch')}</h3>
                          <p>{t('knowledge.adjustMsg')}</p>
                        </div>
                      )
                    ) : (
                      <div className={s.noteGrid}>
                        {filtered.map(n => (
                          <KnowledgeCard
                            key={n.id}
                            note={n}
                            insight={insights.get(n.id)}
                            exporting={exportingId === n.id}
                            onPin={handlePin}
                            onExport={handleExport}
                            onSelectTag={setActiveTag}
                          />
                        ))}
                      </div>
                    )}
                  </div>
                </>
              )}
            </>
          )}
        </div>
      )}

      {/* The organize workbench: where imported-but-unmatched notes are
          assigned to a real project (the ADR-0023 landing counterpart). It
          stays mounted in both sub views — that is how the backlog count
          reaches the tab strip — and it is simply hidden while the note list
          is on screen. The panel carries the `hidden` attribute rather than a
          class, so the browser hides it without any CSS of our own. */}
      <div
        role="tabpanel"
        id="knowledge-notes-panel-organize"
        aria-labelledby="knowledge-notes-tab-organize"
        hidden={sub !== 'organize'}
      >
        <KnowledgeOrganize onPendingChange={onPendingOrganize} />
      </div>
    </>
  )
}
