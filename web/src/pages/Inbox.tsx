import { useEffect, useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import {
  MERGE_TOP_K,
  approveWikiPage,
  cancelCompileJob,
  createTodo,
  deleteTodo,
  findMergeCandidates,
  getProjects,
  getTodoCounts,
  latestReviewReport,
  listCompileJobs,
  listPendingWikiPages,
  listTodos,
  mergeWikiPages,
  rejectWikiPage,
  reorderTodos,
  startCompileJob,
  startLintJob,
  toggleTodo,
  type CompileJob,
  type MergeCandidate,
  type MergeCandidateReport,
  type Project,
  type ReviewFinding,
  type ReviewSnapshot,
  type Todo,
  type WikiPendingPage,
} from '../api/client'
import Icon from '../components/Icon'
import PageShell from '../components/PageShell'
import WeeklyDigest from '../components/WeeklyDigest'
import { useConfirmClick } from '../hooks/useConfirmClick'
import s from './Inbox.module.css'

// One place that answers "what needs me now?", in the same two-column shape as
// Settings (ADR-0091): a sticky vertical list on the left, the selected queue
// on the right. All five queues are worked IN PLACE — no detour through the
// dashboard's project detail, /review's horizontal strip, or /code-review.

type TabKey = 'todos' | 'review' | 'merge' | 'jobs' | 'code'
const TAB_KEYS: TabKey[] = ['todos', 'review', 'merge', 'jobs', 'code']
const TAB_ICONS: Record<TabKey, 'check' | 'book' | 'layers' | 'refresh' | 'shield'> = {
  todos: 'check', review: 'book', merge: 'layers', jobs: 'refresh', code: 'shield',
}

interface Counts {
  todos: number
  review: number
  merge: number
  jobs: number
  code: number
  failed: number
}

const EMPTY_COUNTS: Counts = { todos: 0, review: 0, merge: 0, jobs: 0, code: 0, failed: 0 }

const JOB_ERROR_KEYS: Record<string, string> = {
  interrupted_by_restart: 'review.errInterrupted',
  worker_shutdown: 'review.errShutdown',
  canceled_before_start: 'review.errCanceledEarly',
}

export default function Inbox() {
  const { t } = useTranslation()
  const [searchParams, setSearchParams] = useSearchParams()
  const rawTab = searchParams.get('tab')
  const tab: TabKey = TAB_KEYS.includes(rawTab as TabKey) ? (rawTab as TabKey) : 'todos'
  const focusProject = Number(searchParams.get('project') || 0)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [counts, setCounts] = useState<Counts>(EMPTY_COUNTS)
  const [projects, setProjects] = useState<Project[]>([])
  const [todosByProject, setTodosByProject] = useState<Record<number, Todo[]>>({})
  const [pending, setPending] = useState<WikiPendingPage[]>([])
  const [merge, setMerge] = useState<MergeCandidateReport | null>(null)
  const [dismissedMerge, setDismissedMerge] = useState<string[]>([])
  const [jobs, setJobs] = useState<CompileJob[]>([])
  const [findings, setFindings] = useState<ReviewFinding[]>([])
  const [newTodoTitle, setNewTodoTitle] = useState('')
  const [newTodoProject, setNewTodoProject] = useState(0)
  const [severity, setSeverity] = useState<'all' | 'high' | 'medium' | 'low'>('all')

  const projectName = (id: number) => projects.find(p => p.id === id)?.name ?? `#${id}`

  const load = async (alive: () => boolean) => {
    let failedCount = 0
    const settled = <T,>(p: Promise<T>, fallback: T): Promise<T> =>
      p.catch(() => { failedCount += 1; return fallback })

    const [todoCounts, projectList, pendingPages, mergeReport, jobList, review] = await Promise.all([
      settled(getTodoCounts(), []),
      settled(getProjects(), [] as Project[]),
      settled(listPendingWikiPages(0), [] as WikiPendingPage[]),
      settled(findMergeCandidates(0, MERGE_TOP_K), null as MergeCandidateReport | null),
      settled(listCompileJobs(0, '', 100), [] as CompileJob[]),
      settled(latestReviewReport(), { findings: [] } as unknown as ReviewSnapshot),
    ])
    if (!alive()) return

    const todoProjectIds = todoCounts.filter(x => x.total > 0).map(x => x.project_id)
    const loadedTodos = await Promise.all(
      todoProjectIds.map(pid => settled(listTodos(pid), [] as Todo[])),
    )
    if (!alive()) return

    const byProject: Record<number, Todo[]> = {}
    todoProjectIds.forEach((pid, i) => { byProject[pid] = loadedTodos[i] })

    setProjects(projectList)
    setTodosByProject(byProject)
    setPending(pendingPages)
    setMerge(mergeReport)
    setJobs(jobList)
    setFindings(review.findings ?? [])
    setCounts({
      todos: todoCounts.reduce((n, x) => n + (x.count ?? 0), 0),
      review: pendingPages.length,
      merge: mergeReport?.candidates?.length ?? 0,
      jobs: jobList.filter(j => j.status === 'failed').length,
      code: (review.findings ?? []).filter(f => f.verdict !== 'dismissed').length,
      failed: failedCount,
    })
    setLoading(false)
  }

  useEffect(() => {
    let alive = true
    void load(() => alive) // eslint-disable-line react-hooks/set-state-in-effect
    return () => { alive = false }
  }, [])

  const reload = () => {
    setBusy(true)
    void load(() => true).finally(() => setBusy(false))
  }

  const runAction = (action: () => Promise<unknown>) => {
    setBusy(true)
    void Promise.resolve().then(action).then(reload, reload)
  }

  const switchTab = (key: TabKey) => {
    const next = new URLSearchParams(searchParams)
    if (key === 'todos') next.delete('tab')
    else next.set('tab', key)
    next.delete('project')
    setSearchParams(next)
  }

  // --- Todos (migrated from ProjectDetail's TodoSection, ADR-0091) -----------
  const todoGroups = useMemo(() =>
    Object.entries(todosByProject)
      .map(([id, items]) => ({ project: projects.find(p => p.id === Number(id)), items }))
      .filter((g): g is { project: Project; items: Todo[] } => !!g.project && g.items.length > 0)
      .filter(g => !focusProject || g.project.id === focusProject),
  [todosByProject, projects, focusProject])

  const onAddTodo = () => {
    const title = newTodoTitle.trim()
    const pid = newTodoProject || focusProject || projects[0]?.id
    if (!title || !pid) return
    runAction(async () => {
      await createTodo(pid, title)
      setNewTodoTitle('')
    })
  }

  const onMoveTodo = (pid: number, index: number, direction: number) => {
    const list = todosByProject[pid]
    const target = index + direction
    if (!list || target < 0 || target >= list.length) return
    const reordered = [...list]
    const [item] = reordered.splice(index, 1)
    reordered.splice(target, 0, item)
    setTodosByProject(prev => ({ ...prev, [pid]: reordered }))
    runAction(() => reorderTodos(reordered.map(x => x.id)))
  }

  // --- Merge pairs (local ephemeral ignore, two-click adopt) ----------------
  const mergeKey = (c: MergeCandidate) => `${c.loser_id}>${c.winner_id}`
  const mergePairs = (merge?.candidates ?? []).filter(c => !dismissedMerge.includes(mergeKey(c)))

  // --- Jobs ----------------------------------------------------------------
  const visibleJobs = jobs.filter(j => j.status === 'failed' || j.status === 'queued' || j.status === 'running')
  const onRetryJob = (job: CompileJob) => runAction(() =>
    job.kind === 'lint'
      ? startLintJob(job.project_id)
      : startCompileJob(job.project_id, job.requested_notes || 20))
  const onMerge = (c: MergeCandidate) =>
    runAction(() => mergeWikiPages(c.loser_id, c.winner_id))

  // --- Code review findings ------------------------------------------------
  const visibleFindings = findings.filter(f =>
    f.verdict !== 'dismissed' && (severity === 'all' || f.severity === severity))
  const findingGroups = useMemo(() => {
    const map = new Map<string, ReviewFinding[]>()
    for (const f of visibleFindings) {
      const key = `${f.repo_path}\u0000${f.file_path}`
      const list = map.get(key) ?? []
      list.push(f)
      map.set(key, list)
    }
    return [...map.entries()].map(([key, items]) => {
      const [repo, file] = key.split('\u0000')
      return { key, repo, file, items: items.sort((a, b) => a.line - b.line) }
    })
  }, [visibleFindings])

  const navCount = (key: TabKey) => counts[key]

  return (
    <PageShell header={
      <p className="section-desc">{t('inbox.desc', { defaultValue: '所有需要你决定的事，一处看完。' })}</p>
    }>
      <div className={s.layout}>
        <div className={s.navColumn}>
          <nav className={s.nav} role="tablist" aria-orientation="vertical" aria-label={t('inbox.title')}>
            {TAB_KEYS.map(key => (
              <button
                key={key}
                type="button"
                role="tab"
                id={`inbox-tab-${key}`}
                aria-selected={tab === key}
                aria-controls={`inbox-panel-${key}`}
                tabIndex={tab === key ? 0 : -1}
                className={s.navItem}
                onClick={() => switchTab(key)}
                onKeyDown={e => {
                  const i = TAB_KEYS.indexOf(key)
                  if (e.key === 'ArrowDown') switchTab(TAB_KEYS[(i + 1) % TAB_KEYS.length])
                  else if (e.key === 'ArrowUp') switchTab(TAB_KEYS[(i - 1 + TAB_KEYS.length) % TAB_KEYS.length])
                  else return
                  e.preventDefault()
                }}
              >
                <Icon name={TAB_ICONS[key]} size={14} />
                <span>{t(`inbox.${key}Tab`)}</span>
                <span className={s.navCount}>{navCount(key)}</span>
              </button>
            ))}
          </nav>
        </div>

        <div className={s.panel} role="tabpanel" id={`inbox-panel-${tab}`} aria-labelledby={`inbox-tab-${tab}`}>
          {counts.failed > 0 && (
            <p className={s.failed} role="status">
              {t('inbox.unreadable', {
                count: counts.failed,
                defaultValue: '{{count}} 个队列读取失败，下面的计数可能偏少',
              })}
            </p>
          )}
          {loading ? (
            <p className="section-desc">{t('common.loading', { defaultValue: '加载中…' })}</p>
          ) : (
            <>
              <div className={s.panelHead}>
                <p className={s.summary}>{t(`inbox.${tab}Summary`, { count: navCount(tab) })}</p>
                <div className={s.panelHeadActions}>
                  <button type="button" className={s.refresh} onClick={reload} disabled={busy}>
                    {t('review.reload')}
                  </button>
                  {focusProject > 0 && tab === 'todos' && (
                    <button
                      type="button"
                      className={s.settingsLink}
                      onClick={() => { const next = new URLSearchParams(); setSearchParams(next) }}
                    >
                      {t('inbox.showAllProjects')}
                    </button>
                  )}
                </div>
              </div>

              {tab === 'todos' && (
                <>
                  <WeeklyDigest />
                  <div className={s.todoAdd}>
                    <input
                      type="text"
                      value={newTodoTitle}
                      onChange={e => setNewTodoTitle(e.target.value)}
                      onKeyDown={e => { if (e.key === 'Enter') onAddTodo() }}
                      placeholder={t('todo.addPlaceholder')}
                      aria-label={t('todo.addPlaceholder')}
                      className="form-input"
                    />
                    <select
                      className="form-input"
                      value={newTodoProject || focusProject || projects[0]?.id || ''}
                      onChange={e => setNewTodoProject(Number(e.target.value))}
                      aria-label={t('inbox.todoProject')}
                    >
                      {projects.map(p => <option key={p.id} value={p.id}>{p.name}</option>)}
                    </select>
                    <button
                      type="button"
                      className="btn btn-primary btn-sm"
                      disabled={busy || !newTodoTitle.trim()}
                      onClick={onAddTodo}
                    >
                      {t('todo.add')}
                    </button>
                  </div>
                  {todoGroups.length === 0 ? (
                    <p className={s.empty}>{t('inbox.todosEmpty')}</p>
                  ) : (
                    <div className={s.groups}>
                      {todoGroups.map(({ project, items }) => (
                        <section key={project.id} className={s.group}>
                          <h3 className={s.groupTitle}>
                            <span>{project.name}</span>
                            <span className={s.navCount}>{items.filter(x => !x.completed).length}</span>
                          </h3>
                          <ul className={s.todoList}>
                            {items.map((todo, i) => (
                              <TodoRow
                                key={todo.id}
                                todo={todo}
                                index={i}
                                last={i === items.length - 1}
                                busy={busy}
                                onToggle={() => runAction(() => toggleTodo(todo.id))}
                                onMove={dir => onMoveTodo(project.id, i, dir)}
                                onDelete={() => runAction(() => deleteTodo(todo.id))}
                              />
                            ))}
                          </ul>
                        </section>
                      ))}
                    </div>
                  )}
                </>
              )}

              {tab === 'review' && (
                <>
                  <div className={s.panelHeadActions}>
                    <Link to="/review" className={s.settingsLink}>{t('inbox.reviewOpenFull')}</Link>
                  </div>
                  {pending.length === 0 ? (
                    <p className={s.empty}>{t('inbox.reviewEmpty')}</p>
                  ) : (
                    <ul className={s.reviewList}>
                      {pending.map(item => (
                        <li key={item.page.id} className={s.reviewItem}>
                          <div className={s.reviewInfo}>
                            <strong>{item.page.title || item.page.slug}</strong>
                            <span className={s.reviewMeta}>{projectName(item.page.project_id)}</span>
                          </div>
                          <div className={s.reviewActions}>
                            <button type="button" className="btn btn-sm btn-primary" disabled={busy}
                              onClick={() => runAction(() => approveWikiPage(item.page.id))}>
                              {t('inbox.approve')}
                            </button>
                            <button type="button" className="btn btn-sm btn-ghost" disabled={busy}
                              onClick={() => runAction(() => rejectWikiPage(item.page.id))}>
                              {t('inbox.reject')}
                            </button>
                          </div>
                        </li>
                      ))}
                    </ul>
                  )}
                </>
              )}

              {tab === 'merge' && (
                <>
                  <div className={s.panelHeadActions}>
                    <Link to="/review?view=merge" className={s.settingsLink}>{t('inbox.mergeOpenFull')}</Link>
                  </div>
                  {mergePairs.length === 0 ? (
                    <p className={s.empty}>{t('inbox.mergeEmpty')}</p>
                  ) : (
                    <ul className={s.cardList}>
                      {mergePairs.map(c => (
                        <MergePairRow
                          key={mergeKey(c)}
                          item={c}
                          busy={busy}
                          onIgnore={() => setDismissedMerge(d => [...d, mergeKey(c)])}
                          onMerge={() => onMerge(c)}
                        />
                      ))}
                    </ul>
                  )}
                </>
              )}

              {tab === 'jobs' && (
                <>
                  <div className={s.panelHeadActions}>
                    <Link to="/review?view=jobs" className={s.settingsLink}>{t('inbox.jobsOpenFull')}</Link>
                  </div>
                  {visibleJobs.length === 0 ? (
                    <p className={s.empty}>{t('inbox.jobsEmpty')}</p>
                  ) : (
                    <ul className={s.cardList}>
                      {visibleJobs.map(job => (
                        <JobCardRow
                          key={job.id}
                          job={job}
                          projectName={projectName(job.project_id)}
                          busy={busy}
                          onRetry={() => onRetryJob(job)}
                          onCancel={() => runAction(() => cancelCompileJob(job.id))}
                        />
                      ))}
                    </ul>
                  )}
                </>
              )}

              {tab === 'code' && (
                <>
                  <div className={s.panelHeadActions}>
                    <div className={s.severityFilter} role="group" aria-label={t('codeReview.filterLabel', { defaultValue: '严重程度' })}>
                      {(['all', 'high', 'medium', 'low'] as const).map(level => (
                        <button
                          key={level}
                          type="button"
                          aria-pressed={severity === level}
                          className={severity === level ? s.severityActive : ''}
                          onClick={() => setSeverity(level)}
                        >
                          {t(`codeReview.severityLabel.${level}`)}
                        </button>
                      ))}
                    </div>
                    <Link to="/code-review" className={s.settingsLink}>{t('inbox.codeOpenFull')}</Link>
                  </div>
                  {findingGroups.length === 0 ? (
                    <p className={s.empty}>{t('inbox.codeEmpty')}</p>
                  ) : (
                    <div className={s.groups}>
                      {findingGroups.map(g => (
                        <section key={g.key} className={s.group}>
                          <h3 className={s.groupTitle}>
                            <span>{g.file}</span>
                            <span className={s.navCount}>{g.items.length}</span>
                          </h3>
                          <ul className={s.findingList}>
                            {g.items.map(f => (
                              <li key={f.id} className={s.findingRow}>
                                <span className={`${s.severityTag} ${s[`severity_${f.severity}`] ?? ''}`}>
                                  {t(`codeReview.severityLabel.${f.severity}`)}
                                </span>
                                <span className={s.findingRule}>{f.rule}</span>
                                <span className={s.findingMeta}>{f.line > 0 ? `:${f.line}` : ''}</span>
                              </li>
                            ))}
                          </ul>
                        </section>
                      ))}
                    </div>
                  )}
                </>
              )}
            </>
          )}
        </div>
      </div>
    </PageShell>
  )
}

function TodoRow({ todo, index, last, busy, onToggle, onMove, onDelete }: {
  todo: Todo
  index: number
  last: boolean
  busy: boolean
  onToggle: () => void
  onMove: (dir: number) => void
  onDelete: () => void
}) {
  const { t } = useTranslation()
  const { armed, click } = useConfirmClick(onDelete)
  return (
    <li className={`${s.todoRow} ${todo.completed ? s.todoCompleted : ''} ${last ? s.rowLast : ''}`}>
      <input type="checkbox" checked={todo.completed} disabled={busy} onChange={onToggle} />
      <span className={s.todoTitle}>{todo.title}</span>
      <div className={s.rowActions}>
        <button type="button" className="btn-icon" disabled={busy || index === 0}
          onClick={() => onMove(-1)} title={t('todo.moveUp')} aria-label={t('todo.moveUp')}>
          <Icon name="arrow-up" size={13} />
        </button>
        <button type="button" className="btn-icon" disabled={busy || last}
          onClick={() => onMove(1)} title={t('todo.moveDown')} aria-label={t('todo.moveDown')}>
          <Icon name="arrow-down" size={13} />
        </button>
        <button
          type="button"
          className={`btn-icon ${armed ? 'btn-delete-confirm' : 'btn-delete'}`}
          disabled={busy}
          onClick={click}
          title={armed ? t('common.confirmDelete') : t('common.delete')}
        >
          <Icon name={armed ? 'warning' : 'close'} size={13} />
        </button>
      </div>
    </li>
  )
}

function MergePairRow({ item, busy, onIgnore, onMerge }: {
  item: MergeCandidate
  busy: boolean
  onIgnore: () => void
  onMerge: () => void
}) {
  const { t } = useTranslation()
  const { armed, click } = useConfirmClick(onMerge)
  return (
    <li className={s.cardItem}>
      <div className={s.cardMain}>
        <span className={s.mergeDirection}>
          <span>{item.loser_slug}</span>
          <span aria-hidden="true">→</span>
          <strong>{item.winner_slug}</strong>
        </span>
        <div className={s.cardMeta}>
          <span>{t('review.mergeScore', { n: item.score })}</span>
          {(item.signals ?? []).map(sig => <span key={sig}>{sig}</span>)}
        </div>
      </div>
      <div className={s.reviewActions}>
        <button type="button" className="btn btn-sm" disabled={busy} onClick={onIgnore}>
          {t('review.mergeIgnore')}
        </button>
        <button type="button" className={`btn btn-sm ${armed ? 'btn-danger' : 'btn-primary'}`}
          disabled={busy} onClick={click}>
          {armed ? t('review.mergeConfirm') : t('review.mergeAdopt')}
        </button>
      </div>
    </li>
  )
}

function JobCardRow({ job, projectName, busy, onRetry, onCancel }: {
  job: CompileJob
  projectName: string
  busy: boolean
  onRetry: () => void
  onCancel: () => void
}) {
  const { t } = useTranslation()
  const active = job.status === 'queued' || job.status === 'running'
  const errorText = job.error ? (JOB_ERROR_KEYS[job.error] ? t(JOB_ERROR_KEYS[job.error]) : job.error) : ''
  return (
    <li className={s.cardItem}>
      <div className={s.cardMain}>
        <div className={s.cardTop}>
          <span className={`${s.statusTag} ${s[`status_${job.status}`] ?? ''}`}>
            {t(`review.status_${job.status}`, { defaultValue: job.status })}
          </span>
          <strong>{t(job.kind === 'lint' ? 'review.kindLint' : 'review.kindCompile')}</strong>
          <span className={s.cardMeta}>{projectName}</span>
        </div>
        {job.notes_total > 0 && active && (
          <p className={s.cardMeta}>
            {t(job.kind === 'lint' ? 'review.lintProgress' : 'review.progress', {
              done: job.notes_done, total: job.notes_total || job.requested_notes,
            })}
          </p>
        )}
        {job.stopped && <p className={s.cardNote}>{t('review.stopped', { reason: job.stopped })}</p>}
        {errorText && <p className={s.cardError}>{t('review.error', { msg: errorText })}</p>}
      </div>
      <div className={s.reviewActions}>
        {active && (
          <button type="button" className="btn btn-sm btn-ghost" disabled={busy} onClick={onCancel}>
            {t('review.cancelJob')}
          </button>
        )}
        {job.status === 'failed' && job.project_id > 0 && (
          <button type="button" className="btn btn-sm btn-primary" disabled={busy} onClick={onRetry}>
            {t('review.retryJob')}
          </button>
        )}
      </div>
    </li>
  )
}
