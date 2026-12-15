// components/ContextRail.tsx — the right column of the desktop shell.
//
// A persistent context rail, not another navigation surface: it answers
// "what is waiting for me, and what changed" without leaving the page you
// are on. Two blocks, each backed by an existing binding:
//
//   1. the review queue — pages the local model compiled that only a human
//      may approve (ADR-0015)
//   2. the knowledge pages that changed last (ADR-0032)
//
// The global search input that used to sit on top of this rail is gone
// (ADR-0038 决策 6): the home page is now a full-page conversation console
// with its own input, and ⌘K still opens the command palette — a second
// search box in the rail made "search" look like a rail feature when it is
// a top-level action. What is left is exactly the context the rail is for:
// things waiting for a decision, and things that just changed.
//
// It collapses to a handle on the right edge and stays that way until the
// user opens it again; the state is remembered per machine.

import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { useLocation, useMatch, useNavigate, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import Icon from './Icon'
import { browseWikiPages, getProjects, listPendingWikiPages, type Project, type WikiPageSummary, type EvidenceItem } from '../api/client'
import { getAssistantCards, subscribeAssistantCards } from '../hooks/assistantCards'
import { stripDoubleClick, stripMouseDown } from '../utils/windowTitlebar'
import s from './ContextRail.module.css'

/**
 * Run a binding call and report its outcome, without letting a synchronous
 * throw escape.
 *
 * The transport throws synchronously when a binding is missing — an older
 * desktop binary running a newer frontend, or a test mock that does not carry
 * the method. A throw inside an effect would take the whole shell down, and
 * the rail is decoration: it degrades to empty lists instead.
 */
function load<T>(run: () => Promise<T>, onValue: (value: T) => void, onFailure: () => void) {
  try {
    run().then(onValue, onFailure)
  } catch {
    onFailure()
  }
}

/** Same landing rule as the inline knowledge cards in HomeKnowledgeAssistant. */
function cardHref(item: EvidenceItem): string {
  if (item.type === 'page') return `/wiki/${item.id}`
  // A note reads on its own page (ADR-0078). A todo has no per-row address —
  // ProjectDetail only focuses ?noteId= — so it keeps landing on the project's
  // todos tab.
  if (item.type === 'note') return `/note/${item.id}`
  const pid = item.project_id && item.project_id > 0 ? item.project_id : 0
  return `/project/${pid}?tab=todos`
}

// The breakpoint where a pinned-open rail stops being layout and becomes an
// overlay. Must match the @media rule in ContextRail.module.css.
const OVERLAY_QUERY = '(max-width: 1024px)'
function readOverlay(): boolean {
  try {
    return window.matchMedia?.(OVERLAY_QUERY).matches ?? false
  } catch {
    return false
  }
}


interface Props {
  /** True when the rail is folded away to its handle. */
  collapsed: boolean
  onToggle: (collapsed: boolean) => void
}

export default function ContextRail({ collapsed, onToggle }: Props) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [pending, setPending] = useState<{ id: number; title: string }[] | null>(null)
  const [recent, setRecent] = useState<WikiPageSummary[] | null>(null)
  // A stable snapshot function is required by useSyncExternalStore; the store
  // returns a stable object until a new answer lands, so no re-render loop.
  const cards = useSyncExternalStore(subscribeAssistantCards, getAssistantCards, getAssistantCards)

  // The rail's scope follows TWO focus sources, routing first:
  //
  //   1. ROUTING — the user opened /project/:id. That navigation IS an
  //      explicit "show me this project's context" gesture: the queue and the
  //      recently-updated list switch to that project while the route lasts.
  //      (An earlier revision deliberately ignored routing; the user's field
  //      feedback overruled it — a rail that sits still while you click
  //      through projects reads as broken, not as stable.)
  //   2. CONVERSATION — on non-project routes (the chat console), the newest
  //      settled answer's single involved project pins the scope; multi- or
  //      no-project answers keep the whole-library view, where a per-project
  //      filter would just hide the other projects' items.
  //
  // The effect re-runs on every settled answer and every route change, so a
  // fresh compilation or a project hop lands without leaving the page.
  const location = useLocation()
  const [searchParams] = useSearchParams()
  const routeMatch = useMatch('/project/:id')
  const routeProjectId = routeMatch ? Number(routeMatch.params.id) : 0
  const isConsole = location.pathname === '/'
  const isDashboard = location.pathname === '/dashboard'
  // The knowledge page owns a ?project= scope; the rail must follow it or it
  // keeps showing the whole library while the page underneath is filtered.
  const queryProjectId = Number(searchParams.get('project') ?? '0') || 0
  const explicitProjectId = routeProjectId > 0 ? routeProjectId : queryProjectId
  // "This answer mentioned…" belongs to the console only. On the dashboard
  // and knowledge pages it is a stale conversation leaking into a page that
  // has its own scope, which is why all three used to read identically.
  const dialogFocus = isConsole && cards.projectCards.length === 1 ? cards.projectCards[0] : null
  const focusProjectId = explicitProjectId > 0 ? explicitProjectId : dialogFocus?.id ?? 0
  // The heading badge needs a NAME, and a bare route only carries the id:
  // resolve it from the conversation cards when they mention the project,
  // otherwise fetch the project list once and keep an id→name map.
  const [projects, setProjects] = useState<Project[]>([])
  const projectNames = useMemo(() => {
    const map: Record<number, string> = {}
    for (const p of projects) map[p.id] = p.name
    return map
  }, [projects])
  const focusProjectName =
    explicitProjectId > 0
      ? projectNames[explicitProjectId] ??
        (dialogFocus?.id === explicitProjectId ? dialogFocus.name : null)
      : dialogFocus?.name ?? null
  // A multi-project answer cannot pick one scope, so the global list stays —
  // but SAY it's global, or the unfiltered queue reads like a bug.
  const showLibraryBadge = isConsole && explicitProjectId === 0 && cards.projectCards.length > 1

  // One fetch serves both name resolution and the dashboard's starred list.
  // The project list is stable for the life of the window, so a scope hop
  // should never re-fetch it just to look up a name it already holds.
  const triedProjectIds = useRef(new Set<number>())
  useEffect(() => {
    let cancelled = false
    load(
      () => getProjects(),
      list => { if (!cancelled) setProjects(list ?? []) },
      () => {},
    )
    return () => { cancelled = true }
  }, [])

  // A project created after launch — a scan in Settings, a new project on the
  // dashboard — is not in that snapshot, and the scope's heading badge, the
  // queue placeholder and the overview block all resolve names from it. Re-read
  // the list when the scope names a project the map does not know yet. The ref
  // keeps a deleted project from turning this into a fetch loop: each id is
  // asked for once per window.
  useEffect(() => {
    if (explicitProjectId <= 0 || projectNames[explicitProjectId]) return
    if (triedProjectIds.current.has(explicitProjectId)) return
    triedProjectIds.current.add(explicitProjectId)
    let cancelled = false
    load(
      () => getProjects(),
      list => { if (!cancelled) setProjects(list ?? []) },
      () => {},
    )
    return () => { cancelled = true }
  }, [explicitProjectId, projectNames])

  useEffect(() => {
    let cancelled = false
    load(
      () => listPendingWikiPages(focusProjectId),
      pages => { if (!cancelled) setPending((pages ?? []).map(p => ({ id: p.page.id, title: p.page.title }))) },
      () => { if (!cancelled) setPending([]) },
    )
    load(
      () => browseWikiPages(focusProjectId, 6),
      pages => { if (!cancelled) setRecent(pages ?? []) },
      () => { if (!cancelled) setRecent([]) },
    )
    return () => { cancelled = true }
  }, [focusProjectId, cards.messageId])

  // Below 1024px the rail stops taking layout width: an open rail overlays the
  // centre page (same breakpoint as the CSS), so narrow windows never lose
  // body columns to context. The handle's click opens the overlay; a backdrop
  // click closes it again.
  const [overlay, setOverlay] = useState(readOverlay)
  useEffect(() => {
    if (typeof window.matchMedia !== 'function') return
    const mql = window.matchMedia(OVERLAY_QUERY)
    const onChange = () => setOverlay(mql.matches)
    mql.addEventListener?.('change', onChange)
    return () => mql.removeEventListener?.('change', onChange)
  }, [])

  // A settled answer with citations is the rail's one content event, so while
  // folded the rail opens ONCE for that answer — a rail that stays shut while
  // its content happens is a handle, not a rail. Where opening would fight
  // the reader it does not fire (narrow viewport overlays the page; a
  // non-console route means the answer is not this page's context): the
  // folded handle says "new evidence" instead, and the reader opens it in
  // their own time. Re-opening for the SAME answer after the user closed it
  // again would be the fight the guard exists for.
  const lastEvidence = useRef('')
  const autoOpenedFor = useRef('')
  const [unseenEvidence, setUnseenEvidence] = useState(false)
  useEffect(() => {
    const hasEvidence = cards.projectCards.length > 0 || cards.knowledgeCards.length > 0
    if (!cards.messageId || !hasEvidence) return
    if (cards.messageId === lastEvidence.current) return
    lastEvidence.current = cards.messageId
    if (!collapsed) return
    if (isConsole && !overlay && autoOpenedFor.current !== cards.messageId) {
      autoOpenedFor.current = cards.messageId
      onToggle(false)
      return
    }
    setUnseenEvidence(true)
  }, [cards, collapsed, overlay, isConsole, onToggle])
  // Opening the rail is how the reader answers the hint. The acknowledgement
  // lives in RENDER, not an effect: any path that opens the rail (handle,
  // top bar, the auto-open above) flips `collapsed`, and adjusting state for
  // a prop change during render is React's sanctioned pattern — an effect
  // here would fire after paint and lint as a cascading render.
  const [wasCollapsed, setWasCollapsed] = useState(collapsed)
  if (wasCollapsed !== collapsed) {
    setWasCollapsed(collapsed)
    if (!collapsed) setUnseenEvidence(false)
  }

  if (collapsed) {
    // The folded handle is the rail's whole presence, so it carries the one
    // signal that matters. New evidence outranks the pending count: it is
    // about what just happened, not what has been waiting.
    const waiting = pending?.length ?? 0
    return (
      <button
        type="button"
        className={s.handle}
        onClick={() => onToggle(false)}
        aria-label={unseenEvidence ? t('shell.contextNewEvidence') : t('shell.contextShow')}
        title={unseenEvidence ? t('shell.contextNewEvidence') : t('shell.contextShow')}
      >
        <Icon name="panel-right" size={16} />
        {unseenEvidence ? (
          <span className={`${s.handleCount} ${s.handleNew}`}>{t('shell.contextNewEvidence')}</span>
        ) : waiting > 0 ? (
          <span className={s.handleCount}>{waiting}</span>
        ) : null}
      </button>
    )
  }

  const rail = (
    <aside className={s.rail} data-overlay={overlay || undefined} aria-label={t('shell.contextTitle')}>
      <header
        className={s.head}
        onMouseDown={stripMouseDown}
        onDoubleClick={stripDoubleClick}
      >
        {/* The fold lives in the top bar (one control for one state); the
            folded handle on the right edge is the other way back. */}
        <h2 className={s.headTitle}>{t('shell.contextTitle')}</h2>
      </header>

      {/* The newest answer's evidence, lifted out of the chat stream so the
          rail is one place for "what this conversation touched". Each card is
          a link, so a citation stays actionable without scrolling back.

          Hidden on a project-detail route: there the rail IS the project's
          context — "this turn mentioned…" is chat-scoped talk that means
          nothing on a page you navigated to. Back on the console they return.

          When nothing was cited, the two blocks share ONE line instead of two
          titled blocks reading "暂无" — that was 140px of chrome on every page
          saying nothing, and it pushed the one block that does have content
          (recently updated) below the fold of the rail. */}
      {isConsole && (cards.projectCards.length === 0 && cards.knowledgeCards.length === 0 ? (
        <p className={s.empty}>{t('shell.contextEmpty')}</p>
      ) : (
        <>
          {cards.projectCards.length > 0 && (
            <section role="group" aria-label={t('shell.answerProjects')} className={s.block} data-kind="projects">
              <h3 className={s.blockTitle}>
                <span>{t('shell.answerProjects')}</span>
                <span className={s.count}>{cards.projectCards.length}</span>
              </h3>
              <ul className={s.list}>
                {cards.projectCards.map(p => (
                  <li key={p.id}>
                    <button type="button" className={s.item} onClick={() => navigate(`/project/${p.id}`)}>
                      <span className={s.itemTitle}>{p.name}</span>
                      <span className={s.itemMeta}>{p.root_path}</span>
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          )}

          {cards.knowledgeCards.length > 0 && (
            <section role="group" aria-label={t('shell.answerKnowledge')} className={s.block} data-kind="knowledge">
              <h3 className={s.blockTitle}>
                <span>{t('shell.answerKnowledge')}</span>
                <span className={s.count}>{cards.knowledgeCards.length}</span>
              </h3>
              <ul className={s.list}>
                {cards.knowledgeCards.map(item => (
                  <li key={`${item.ref || item.id}-${item.id}`}>
                    <button type="button" className={s.item} onClick={() => navigate(cardHref(item))}>
                      <span className={s.itemTitle}>
                        {item.ref && <span className={s.itemRef}>[{item.ref}]</span>}
                        {item.title}
                      </span>
                      {item.project_name && <span className={s.itemMeta}>{item.project_name}</span>}
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          )}
        </>
      ))}

      {/* Dashboard has no conversation to cite; its context is the projects
          it summarises. Starred ones first, then whatever else is present —
          the block answers "where do I go from this overview" without adding
          a fourth copy of the review queue. */}
      {isDashboard && projects.length > 0 && (
        <section role="group" aria-label={t('shell.projectOverview')} className={s.block} data-kind="projects">
          <h3 className={s.blockTitle}>
            <span>{t('shell.projectOverview')}</span>
            <span className={s.count}>{Math.min(6, projects.length)}</span>
          </h3>
          <ul className={s.list}>
            {[...projects].sort((a, b) => Number(b.is_starred) - Number(a.is_starred)).slice(0, 6).map(p => (
              <li key={p.id}>
                <button type="button" className={s.item} onClick={() => navigate(`/project/${p.id}`)}>
                  <span className={s.itemTitle}>{p.name}</span>
                  <span className={s.itemMeta}>{p.root_path}</span>
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}

      <section role="group" aria-label={t('shell.pendingTitle')} className={s.block} data-kind="review">
        {/* Same rule as the answer blocks: an empty queue is one muted line,
            not a heading followed by a sentence that repeats it. When the
            scope follows a single project from the newest answer, the project
            name sits in the heading so "whose queue is this" is never a
            guess. */}
        {pending && pending.length === 0 ? (
          <p className={s.empty}>
            {focusProjectName
              ? t('shell.pendingNoneProject', { project: focusProjectName })
              : t('shell.pendingNone')}
          </p>
        ) : (
          <>
            <h3 className={s.blockTitle}>
              <span>{t('shell.pendingTitle')}</span>
              {focusProjectName && <span className={s.scope}>{focusProjectName}</span>}
              {showLibraryBadge && <span className={s.scope}>{t('shell.scopeAllShort')}</span>}
              {pending && pending.length > 0 && <span className={s.count}>{pending.length}</span>}
            </h3>
            {pending === null ? null : (
              <ul className={s.list}>
                {pending.slice(0, 5).map(p => (
                  <li key={p.id}>
                    <button type="button" className={s.item} onClick={() => navigate('/review')}>
                      <span className={s.itemTitle}>{p.title}</span>
                    </button>
                  </li>
                ))}
                {pending.length > 5 && (
                  <li>
                    <button type="button" className={s.more} onClick={() => navigate('/review')}>
                      {t('shell.pendingMore', { count: pending.length - 5 })}
                    </button>
                  </li>
                )}
              </ul>
            )}
          </>
        )}
      </section>

      <section role="group" aria-label={t('shell.recentTitle')} className={s.block} data-kind="recent">
        <h3 className={s.blockTitle}>
          <span>{t('shell.recentTitle')}</span>
          {focusProjectName && <span className={s.scope}>{focusProjectName}</span>}
          {showLibraryBadge && <span className={s.scope}>{t('shell.scopeAllShort')}</span>}
        </h3>
        {recent === null ? null : recent.length === 0 ? (
          <p className={s.empty}>
            {focusProjectName
              ? t('shell.recentEmptyProject', { project: focusProjectName })
              : t('shell.recentEmpty')}
          </p>
        ) : (
          <ul className={s.list}>
            {recent.map(p => (
              <li key={p.id}>
                <button type="button" className={s.item} onClick={() => navigate(`/wiki/${p.id}`)}>
                  <span className={s.itemTitle}>{p.title}</span>
                  <span className={s.itemMeta}>{p.updated_at.slice(0, 10)}</span>
                </button>
              </li>
            ))}
          </ul>
        )}
      </section>
    </aside>
  )

  if (!overlay) return rail
  // Overlay mode: the backdrop is the click-away, so a wide rail never traps
  // the reader inside context they did not ask to keep open.
  return (
    <>
      <button
        type="button"
        className={s.backdrop}
        aria-label={t('shell.contextHide')}
        onClick={() => onToggle(true)}
      />
      {rail}
    </>
  )
}
