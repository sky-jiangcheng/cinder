import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  confirmSkillPlan, listSkillPlans, prepareSkillPlan, writeSkillReport,
  type SkillPlanRecord, type SkillRecord, type SkillReportResult,
} from '../../api/client'
import s from './SkillsSection.module.css'

interface Props {
  skills: SkillRecord[]
  showMessage: (msg: string) => void
}

interface PlanRepo {
  repo: string
  local_path: string
  target_branch: string
  listed_actual_branch: string
  branch_difference: boolean
  branch_missing: boolean
  git_exists: boolean
}

interface PlanData {
  sheet: string
  project: string
  status: string
  network_accessed: boolean
  workbook_sha256: string
  repositories: PlanRepo[]
}

interface PlanDecision {
  approved?: boolean
  pull_latest?: boolean
  save_mode?: string
  summary?: string
  branches?: Record<string, string>
}

function parsePlan(raw: string): PlanData | null {
  try {
    const data = JSON.parse(raw) as PlanData
    return Array.isArray(data.repositories) ? data : null
  } catch {
    return null
  }
}

function parseDecision(raw: string): PlanDecision {
  try {
    return JSON.parse(raw) as PlanDecision
  } catch {
    return {}
  }
}

// Keyed by plan id in the parent so every new card starts with clean state.
function PlanApprovalForm({ plan, branches, onConfirm }: {
  plan: PlanData
  branches: Record<string, string>
  onConfirm: (decision: Record<string, unknown>) => void
}) {
  const { t } = useTranslation()
  const [pullLatest, setPullLatest] = useState(false)
  const [saveMode, setSaveMode] = useState('')
  const [workspaceStatus, setWorkspaceStatus] = useState('')
  const [summary, setSummary] = useState('')
  const [ackDiff, setAckDiff] = useState(false)
  const hasDiff = plan.repositories.some((r) => r.branch_difference || r.branch_missing)
  const ready = (!hasDiff || ackDiff) && saveMode.trim() !== '' && summary.trim() !== '' &&
    plan.repositories.every((r) => (branches[r.repo] ?? '').trim() !== '')

  return (
    <div className={s.planForm}>
      {hasDiff && (
        <label className={s.check}>
          <input type="checkbox" checked={ackDiff} onChange={(e) => setAckDiff(e.target.checked)} />
          {t('settings.skillsPlanAckDiff')}
        </label>
      )}
      <label className={s.check}>
        <input type="checkbox" checked={pullLatest} onChange={(e) => setPullLatest(e.target.checked)} />
        {t('settings.skillsPlanPull')}
      </label>
      <input
        type="text" value={workspaceStatus} onChange={(e) => setWorkspaceStatus(e.target.value)}
        placeholder={t('settings.skillsPlanWorkspaceStatus')} aria-label={t('settings.skillsPlanWorkspaceStatus')}
      />
      <input
        type="text" value={saveMode} onChange={(e) => setSaveMode(e.target.value)}
        placeholder={t('settings.skillsPlanSaveMode')} aria-label={t('settings.skillsPlanSaveMode')}
      />
      <input
        type="text" value={summary} onChange={(e) => setSummary(e.target.value)}
        placeholder={t('settings.skillsPlanSummary')} aria-label={t('settings.skillsPlanSummary')}
      />
      <div className={s.panelRow}>
        <button
          type="button" className="btn btn-primary btn-sm" disabled={!ready}
          onClick={() => onConfirm({
            approved: true, pull_latest: pullLatest, save_mode: saveMode, summary,
            workspace_status: workspaceStatus, ack_differences: hasDiff, branches,
          })}
        >
          {t('settings.skillsPlanApprove')}
        </button>
        <button type="button" className="btn btn-secondary btn-sm" onClick={() => onConfirm({ approved: false })}>
          {t('settings.skillsPlanReject')}
        </button>
      </div>
    </div>
  )
}

export default function SkillPlanPanel({ skills, showMessage }: Props) {
  const { t } = useTranslation()
  const [plans, setPlans] = useState<SkillPlanRecord[]>([])
  const [selectedID, setSelectedID] = useState<number>(0)
  const selectedRef = useRef(0)
  const choose = (id: number) => { selectedRef.current = id; setSelectedID(id) }
  const [skill, setSkill] = useState('')
  const [workbook, setWorkbook] = useState('')
  const [workspace, setWorkspace] = useState('')
  const [project, setProject] = useState('')
  const [preparing, setPreparing] = useState(false)
  const [error, setError] = useState('')
  const [branches, setBranches] = useState<Record<string, string>>({})

  const [findings, setFindings] = useState('{\n  "findings": []\n}')
  const [coverage, setCoverage] = useState('')
  const [repoFacts, setRepoFacts] = useState('')
  const [report, setReport] = useState<SkillReportResult | null>(null)

  // One source of truth for approved branches: the table cell and the decision
  // payload both read this map.
  const pickPlan = (rows: SkillPlanRecord[], preferred: number) => {
    const chosen = rows.find((r) => r.id === preferred) ?? rows[0] ?? null
    choose(chosen?.id ?? 0)
    const parsed = chosen ? parsePlan(chosen.plan_json) : null
    setBranches(Object.fromEntries((parsed?.repositories ?? []).map((r) => [r.repo, r.target_branch])))
  }

  const load = useCallback(() => {
    listSkillPlans('', 20).then((rows) => {
      setPlans(rows)
      pickPlan(rows, selectedRef.current)
    }).catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => { load() }, [load])

  const selected = plans.find((p) => p.id === selectedID) ?? null
  const plan = selected ? parsePlan(selected.plan_json) : null
  const decision = selected ? parseDecision(selected.decision_json) : {}

  const handlePrepare = () => {
    setError('')
    setPreparing(true)
    prepareSkillPlan(skill, workbook, workspace, project)
      .then((rec) => {
        showMessage(t('settings.skillsPlanCreated', { id: rec.id }))
        choose(rec.id)
        load()
      })
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
      .finally(() => setPreparing(false))
  }

  const handleConfirm = (approved: boolean, d: Record<string, unknown>) => {
    if (!selected) return
    setError('')
    const payload = approved ? d : { approved: false, reason: t('settings.skillsPlanRejectReason') }
    confirmSkillPlan(selected.id, payload)
      .then(() => {
        showMessage(t(approved ? 'settings.skillsPlanApproved' : 'settings.skillsPlanRejected', { id: selected.id }))
        load()
      })
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
  }

  const handleReport = () => {
    if (!selected) return
    setError('')
    writeSkillReport(selected.id, findings, coverage, repoFacts)
      .then((res) => {
        setReport(res)
        showMessage(t('settings.skillsReportWritten'))
        load()
      })
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
  }

  const scriptSkills = skills.filter((r) => r.enabled && r.allow_scripts)

  return (
    <div className={s.panel}>
      <strong>{t('settings.skillsPlanTitle')}</strong>
      <p className="form-hint">{t('settings.skillsPlanDesc')}</p>

      <div className={s.panelRow}>
        <select value={skill} onChange={(e) => setSkill(e.target.value)} aria-label={t('settings.skillsPlanSkill')}>
          <option value="">{t('settings.skillsPlanSkill')}</option>
          {scriptSkills.map((r) => <option key={r.name} value={r.name}>{r.name}</option>)}
        </select>
        <input
          type="text" value={workbook} onChange={(e) => setWorkbook(e.target.value)}
          placeholder={t('settings.skillsPlanWorkbook')} aria-label={t('settings.skillsPlanWorkbook')}
        />
        <input
          type="text" value={workspace} onChange={(e) => setWorkspace(e.target.value)}
          placeholder={t('settings.skillsPlanWorkspace')} aria-label={t('settings.skillsPlanWorkspace')}
        />
        <input
          type="text" value={project} onChange={(e) => setProject(e.target.value)}
          placeholder={t('settings.skillsPlanProject')} aria-label={t('settings.skillsPlanProject')}
        />
        <button
          type="button" className="btn btn-secondary btn-sm" onClick={handlePrepare}
          disabled={!skill || !workbook || !workspace || !project || preparing}
        >
          {preparing ? t('settings.skillsPlanPreparing') : t('settings.skillsPlanPrepare')}
        </button>
      </div>

      {error && <p className="form-hint" role="alert">{error}</p>}

      {plans.length === 0 ? (
        <p className="form-hint">{t('settings.skillsPlanEmpty')}</p>
      ) : (
        <>
          <div className={s.panelRow}>
            <label className="form-hint" htmlFor="skill-plan-select">{t('settings.skillsPlanSelect')}</label>
            <select id="skill-plan-select" value={selectedID} onChange={(e) => {
              pickPlan(plans, Number(e.target.value))
              setReport(null)
            }}>
              {plans.map((p) => (
                <option key={p.id} value={p.id}>#{p.id} · {p.project} · {p.status}</option>
              ))}
            </select>
          </div>

          {selected && plan && (
            <div className={s.planCard}>
              <div className={s.meta}>
                #{selected.id} · {plan.project} · {plan.sheet} · SHA256 {selected.workbook_sha256.slice(0, 16)}
              </div>
              <div className={s.meta}>{t('settings.skillsPlanWorkbook')}: {selected.workbook}</div>

              <table className={s.table}>
                <thead>
                  <tr>
                    <th>{t('settings.skillsPlanRepo')}</th>
                    <th>{t('settings.skillsPlanTarget')}</th>
                    <th>{t('settings.skillsPlanActual')}</th>
                    <th>{t('settings.skillsPlanApprovedBranch')}</th>
                    <th>{t('settings.skillsPlanGit')}</th>
                  </tr>
                </thead>
                <tbody>
                  {plan.repositories.map((r) => (
                    <tr key={r.repo}>
                      <td><code>{r.repo}</code></td>
                      <td><code>{r.target_branch || '—'}</code></td>
                      <td>
                        <code>{r.listed_actual_branch || '—'}</code>
                        {r.branch_difference && <span className={s.diff}>{t('settings.skillsPlanDiff')}</span>}
                        {r.branch_missing && <span className={s.diff}>{t('settings.skillsPlanMissing')}</span>}
                      </td>
                      <td>
                        {selected.status === 'pending' ? (
                          <input
                            type="text" value={branches[r.repo] ?? ''}
                            onChange={(e) => setBranches((prev) => ({ ...prev, [r.repo]: e.target.value }))}
                            aria-label={`${t('settings.skillsPlanApprovedBranch')} ${r.repo}`}
                          />
                        ) : <code>{decision.branches?.[r.repo] || '—'}</code>}
                      </td>
                      <td>{r.git_exists ? t('settings.skillsPlanGitYes') : t('settings.skillsPlanGitNo')}</td>
                    </tr>
                  ))}
                </tbody>
              </table>

              {selected.status === 'pending' ? (
                <PlanApprovalForm key={selected.id} plan={plan} branches={branches} onConfirm={(d) => handleConfirm(true, d)} />
              ) : (
                <>
                  <p className="form-hint">
                    {t('settings.skillsPlanDecision', { status: selected.status })}
                    {decision.summary ? ` · ${decision.summary}` : ''}
                    {decision.pull_latest !== undefined ? ` · ${t(decision.pull_latest ? 'settings.skillsPlanPullYes' : 'settings.skillsPlanPullNo')}` : ''}
                    {decision.save_mode ? ` · ${decision.save_mode}` : ''}
                  </p>
                  {selected.status === 'approved' && (
                    <div className={s.planForm}>
                      <textarea
                        rows={4} value={findings} onChange={(e) => setFindings(e.target.value)}
                        placeholder={t('settings.skillsReportFindings')} aria-label={t('settings.skillsReportFindings')}
                      />
                      <textarea
                        rows={2} value={coverage} onChange={(e) => setCoverage(e.target.value)}
                        placeholder={t('settings.skillsReportCoverage')} aria-label={t('settings.skillsReportCoverage')}
                      />
                      <textarea
                        rows={2} value={repoFacts} onChange={(e) => setRepoFacts(e.target.value)}
                        placeholder={t('settings.skillsReportFacts')} aria-label={t('settings.skillsReportFacts')}
                      />
                      <button type="button" className="btn btn-primary btn-sm" onClick={handleReport}>
                        {t('settings.skillsReportWrite')}
                      </button>
                      {report && (
                        <div className={s.planForm}>
                          <span className={s.meta}>{report.dir}</span>
                          <span className={s.meta}>{report.files.join(' · ')}</span>
                        </div>
                      )}
                    </div>
                  )}
                </>
              )}
            </div>
          )}
        </>
      )}
    </div>
  )
}
