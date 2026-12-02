import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import {
  findMergeCandidates,
  getProjects,
  getTodoCounts,
  latestReviewReport,
  listCompileJobs,
  listPendingWikiPages,
  type CompileJob,
  type MergeCandidateReport,
  type Project,
  type ReviewSnapshot,
  type TodoCount,
  type WikiPendingPage,
} from '../api/client'
import Icon from '../components/Icon'
import PageShell from '../components/PageShell'
import WeeklyDigest from '../components/WeeklyDigest'
import s from './Inbox.module.css'

// One place that answers "what needs me now?". The underlying queues stay on
// their own pages — this is a triage view, not a second workflow that could
// drift from the first one. Every count comes from the same endpoint its
// destination page uses.

interface Row {
  key: string
  to?: string
  count: number
}

export default function Inbox() {
  const { t } = useTranslation()
  const [rows, setRows] = useState<Row[]>([])
  const [todoCounts, setTodoCounts] = useState<TodoCount[]>([])
  const [projects, setProjects] = useState<Project[]>([])
  const [todosOpen, setTodosOpen] = useState(false)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    let alive = true
    // One bad queue must not blank the whole inbox: each row falls back to
    // its own empty value, so a failed binding shows "0" rather than nothing.
    const settled = <T,>(p: Promise<T>, fallback: T): Promise<T> => p.catch(() => fallback)

    // The review page is one route with five queues: a bare "/review" means
    // "pending". Every row must therefore carry the ?view it counts, or a
    // merge/job count opens the approval queue and reads like a broken link.
    // Todos are different: there is no global todo route. The only place a
    // todo can be worked on is its project's todos tab, so this row expands
    // into one link per project instead of bouncing through the dashboard.
    Promise.all([
      settled(getTodoCounts(), [] as TodoCount[]),
      settled(getProjects(), [] as Project[]),
      settled(listPendingWikiPages(0), [] as WikiPendingPage[]),
      settled(findMergeCandidates(0, 100), { candidates: [] } as unknown as MergeCandidateReport),
      settled(listCompileJobs(0, '', 100), [] as CompileJob[]),
      settled(latestReviewReport(), { findings: [] } as ReviewSnapshot),
    ]).then(([todos, projectList, pending, merge, jobs, review]) => {
      if (!alive) return
      setTodoCounts(todos)
      setProjects(projectList)
      setRows([
        { key: 'todos', count: todos.reduce((n, x) => n + (x.count ?? 0), 0) },
        { key: 'pending', to: '/review', count: pending.length },
        { key: 'merge', to: '/review?view=merge', count: merge.candidates.length },
        { key: 'jobs', to: '/review?view=jobs', count: jobs.filter(j => j.status === 'failed').length },
        { key: 'code', to: '/code-review', count: (review.findings ?? []).filter(f => f.verdict !== 'dismissed').length },
      ])
    }).finally(() => {
      if (alive) setLoading(false)
    })
    return () => { alive = false }
  }, [])

  const total = rows.reduce((n, r) => n + r.count, 0)
  const openTodos = todoCounts.filter(x => x.count > 0)
  const projectName = (id: number) => projects.find(p => p.id === id)?.name ?? `#${id}`

  return (
    <PageShell header={
      <>
        <h1>{t('inbox.title', { defaultValue: '待办收件箱' })}</h1>
        <p className="section-desc">{t('inbox.desc', { defaultValue: '所有需要你决定的事，一处看完。' })}</p>
      </>
    }>
      <WeeklyDigest />
      {loading ? (
        <p className="section-desc">{t('common.loading', { defaultValue: '加载中…' })}</p>
      ) : (
        <>
          <p className={s.summary}>{t('inbox.total', { count: total, defaultValue: '{{count}} 项待处理' })}</p>
          <ul className={s.list}>
            {rows.map(row => (
              <li key={row.key} className={s.row}>
                {row.key === 'todos' ? (
                  <>
                    <button
                      type="button"
                      className={s.rowButton}
                      aria-expanded={todosOpen}
                      onClick={() => setTodosOpen(open => !open)}
                    >
                      <strong>{t('inbox.todos')}</strong>
                      <span className={s.buttonEnd}>
                        <span className={s.count}>{row.count}</span>
                        <Icon name={todosOpen ? 'arrow-up' : 'arrow-down'} size={14} />
                      </span>
                    </button>
                    {todosOpen && (
                      <ul className={s.subList}>
                        {openTodos.map(x => (
                          <li key={x.project_id}>
                            <Link to={`/project/${x.project_id}?tab=todos`}>
                              <span>{projectName(x.project_id)}</span>
                              <span className={s.count}>{x.count}</span>
                            </Link>
                          </li>
                        ))}
                        {openTodos.length === 0 && (
                          <li className={s.subEmpty}>{t('inbox.todosEmpty')}</li>
                        )}
                      </ul>
                    )}
                  </>
                ) : (
                  <Link to={row.to ?? '/'}>
                    <strong>{t(`inbox.${row.key}`, { defaultValue: row.key })}</strong>
                    <span className={s.count}>{row.count}</span>
                  </Link>
                )}
              </li>
            ))}
          </ul>
        </>
      )}
    </PageShell>
  )
}
