import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import {
  findMergeCandidates,
  getTodoCounts,
  latestReviewReport,
  listCompileJobs,
  listPendingWikiPages,
} from '../api/client'
import PageShell from '../components/PageShell'
import WeeklyDigest from '../components/WeeklyDigest'
import s from './Inbox.module.css'

// One place that answers "what needs me now?". The underlying queues stay on
// their own pages — this is a triage view, not a second workflow that could
// drift from the first one. Every count comes from the same endpoint its
// destination page uses.

interface Row {
  key: string
  to: string
  count: number
}

export default function Inbox() {
  const { t } = useTranslation()
  const [rows, setRows] = useState<Row[]>([])
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    let alive = true
    const count = (p: Promise<number>, key: string, to: string): Promise<Row> =>
      p.then(n => ({ key, to, count: n })).catch(() => ({ key, to, count: 0 }))

    Promise.all([
      count(getTodoCounts().then(all => all.reduce((n, x) => n + (x.count ?? 0), 0)), 'todos', '/knowledge'),
      count(listPendingWikiPages(0).then(v => v.length), 'pending', '/review'),
      count(findMergeCandidates(0, 100).then(r => r.candidates.length), 'merge', '/review'),
      count(listCompileJobs(0, '', 100).then(all => all.filter(j => j.status === 'failed').length), 'jobs', '/review'),
      count(latestReviewReport().then(r => (r.findings ?? []).filter(f => f.verdict !== 'dismissed').length), 'code', '/code-review'),
    ]).then(next => {
      if (alive) setRows(next)
    }).finally(() => {
      if (alive) setLoading(false)
    })
    return () => { alive = false }
  }, [])

  const total = rows.reduce((n, r) => n + r.count, 0)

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
                <Link to={row.to}>
                  <strong>{t(`inbox.${row.key}`, { defaultValue: row.key })}</strong>
                  <span className={s.count}>{row.count}</span>
                </Link>
              </li>
            ))}
          </ul>
        </>
      )}
    </PageShell>
  )
}
