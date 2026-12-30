import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  confirmSkillApproval, getProjects, listSkillApprovalItems, listSkillApprovals,
  listSkillExternalAudits, isDesktopRuntime, pickPath, prepareSkillApproval,
  resumeSkillApproval, runSkillControlledUpdate, sendSkillReportToInbox,
  setSkillGitUpdatesEnabled, setSkillApprovalItem, skillGitUpdatesEnabled, writeSkillReport,
  type Project, type SkillApprovalItem, type SkillApprovalRecord,
  type SkillExternalAudit, type SkillRecord, type SkillReportResult,
  type SkillResumeSummary,
} from '../../api/client'
import s from './SkillsTab.module.css'

interface Props {
  skills: SkillRecord[]
  showMessage: (msg: string) => void
}

// Sample shape of the current plan_json snapshot. The generic approval model
// does not fix this structure: it is data produced by one gate script and read
// back for display only (ADR-0099).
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

const reviewStatuses = ['pending', 'in_progress', 'reviewed', 'blocked']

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

// Keyed by approval id in the parent so every new card starts with clean state.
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
      <div className={s.formGrid}>
        {hasDiff && (
          <label className={`${s.check} ${s.fieldWide}`}>
            <input type="checkbox" checked={ackDiff} onChange={(e) => setAckDiff(e.target.checked)} />
            {t('settings.skillsPlanAckDiff')}
          </label>
        )}
        <label className={s.check}>
          <input type="checkbox" checked={pullLatest} onChange={(e) => setPullLatest(e.target.checked)} />
          {t('settings.skillsPlanPull')}
        </label>
        <div className={`${s.field} ${s.fieldWide}`}>
          <label className={s.fieldLabel} htmlFor="skill-plan-workspace-status">{t('settings.skillsPlanWorkspaceStatus')}</label>
          <input
            id="skill-plan-workspace-status"
            type="text" className="form-input" value={workspaceStatus} onChange={(e) => setWorkspaceStatus(e.target.value)}
            placeholder={t('settings.skillsPlanWorkspaceStatus')} aria-label={t('settings.skillsPlanWorkspaceStatus')}
          />
        </div>
        <div className={s.field}>
          <label className={s.fieldLabel} htmlFor="skill-plan-save-mode">{t('settings.skillsPlanSaveMode')}</label>
          <input
            id="skill-plan-save-mode"
            type="text" className="form-input" value={saveMode} onChange={(e) => setSaveMode(e.target.value)}
            placeholder={t('settings.skillsPlanSaveMode')} aria-label={t('settings.skillsPlanSaveMode')}
          />
        </div>
        <div className={s.field}>
          <label className={s.fieldLabel} htmlFor="skill-plan-summary">{t('settings.skillsPlanSummary')}</label>
          <input
            id="skill-plan-summary"
            type="text" className="form-input" value={summary} onChange={(e) => setSummary(e.target.value)}
            placeholder={t('settings.skillsPlanSummary')} aria-label={t('settings.skillsPlanSummary')}
          />
        </div>
      </div>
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
  const [plans, setPlans] = useState<SkillApprovalRecord[]>([])
  const [selectedID, setSelectedID] = useState<number>(0)
  const selectedRef = useRef(0)
  const choose = (id: number) => { selectedRef.current = id; setSelectedID(id) }
  const [skill, setSkill] = useState('')
  const [workbook, setWorkbook] = useState('')
  const [workspace, setWorkspace] = useState('')
  const [project, setProject] = useState('')
  const [preparing, setPreparing] = useState(false)
  const [error, setError] = useState('')
  const [picking, setPicking] = useState<'workbook' | 'workspace' | ''>('')
  const [branches, setBranches] = useState<Record<string, string>>({})

  const [findings, setFindings] = useState('{\n  "findings": []\n}')
  const [coverage, setCoverage] = useState('')
  const [itemFacts, setItemFacts] = useState('')
  const [report, setReport] = useState<SkillReportResult | null>(null)

  // S3 state: controlled external-update opt-in, per-item progress, audit and inbox target.
  const [gitEnabled, setGitEnabled] = useState(false)
  const [progress, setProgress] = useState<SkillApprovalItem[]>([])
  const [progressDraft, setProgressDraft] = useState<Record<string, string>>({})
  const [gitAudit, setGitAudit] = useState<SkillExternalAudit[]>([])
  const [resume, setResume] = useState<SkillResumeSummary | null>(null)
  const [projects, setProjects] = useState<Project[]>([])
  const [inboxProjectID, setInboxProjectID] = useState<number>(0)

  // One source of truth for approved targets: the table cell and the decision
  // payload both read this map.
  const pickPlan = (rows: SkillApprovalRecord[], preferred: number) => {
    const chosen = rows.find((r) => r.id === preferred) ?? rows[0] ?? null
    choose(chosen?.id ?? 0)
    const parsed = chosen ? parsePlan(chosen.plan_json) : null
    setBranches(Object.fromEntries((parsed?.repositories ?? []).map((r) => [r.repo, r.target_branch])))
  }

  const load = useCallback(() => {
    listSkillApprovals('', 20).then((rows) => {
      setPlans(rows)
      pickPlan(rows, selectedRef.current)
    }).catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => { load() }, [load])
  useEffect(() => {
    skillGitUpdatesEnabled().then(setGitEnabled).catch(() => setGitEnabled(false))
    getProjects().then((rows) => {
      setProjects(rows)
      if (rows.length > 0) setInboxProjectID((prev) => prev || rows[0].id)
    }).catch(() => setProjects([]))
  }, [])

  const selected = plans.find((p) => p.id === selectedID) ?? null
  const approvedForS3 = selected?.status === 'approved' ? selected.id : 0

  const refreshS3 = useCallback((planID: number) => {
    Promise.all([
      listSkillApprovalItems(planID), listSkillExternalAudits(planID, 5), resumeSkillApproval(planID),
    ]).then(([rows, audit, summary]) => {
      setProgress(rows)
      setGitAudit(audit)
      setResume(summary)
      setProgressDraft(Object.fromEntries(rows.map((r) => [r.item_key, r.status])))
    }).catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
  }, [])

  useEffect(() => {
    if (approvedForS3) refreshS3(approvedForS3)
  }, [approvedForS3, refreshS3])
  const visibleProgress = approvedForS3 ? progress : []
  const visibleAudit = approvedForS3 ? gitAudit : []
  const visibleResume = approvedForS3 ? resume : null

  const plan = selected ? parsePlan(selected.plan_json) : null
  const decision = selected ? parseDecision(selected.decision_json) : {}
  const fail = (e: unknown) => setError(e instanceof Error ? e.message : String(e))

  const handlePick = (kind: 'workbook' | 'workspace') => {
    setError('')
    setPicking(kind)
    pickPath(kind === 'workbook' ? 'file' : 'dir')
      .then((p) => {
        if (p) (kind === 'workbook' ? setWorkbook : setWorkspace)(p)
      })
      .catch(fail)
      .finally(() => setPicking(''))
  }

  const handlePrepare = () => {
    setError('')
    setPreparing(true)
    prepareSkillApproval(skill, { workbook, workspace, project })
      .then((rec) => {
        showMessage(t('settings.skillsPlanCreated', { id: rec.id }))
        choose(rec.id)
        load()
      })
      .catch(fail)
      .finally(() => setPreparing(false))
  }

  const handleConfirm = (approved: boolean, d: Record<string, unknown>) => {
    if (!selected) return
    setError('')
    const payload = approved ? d : { approved: false, reason: t('settings.skillsPlanRejectReason') }
    confirmSkillApproval(selected.id, payload)
      .then(() => {
        showMessage(t(approved ? 'settings.skillsPlanApproved' : 'settings.skillsPlanRejected', { id: selected.id }))
        load()
      })
      .catch(fail)
  }

  const handleReport = () => {
    if (!selected) return
    setError('')
    writeSkillReport(selected.id, findings, coverage, itemFacts)
      .then((res) => {
        setReport(res)
        showMessage(t('settings.skillsReportWritten'))
        load()
      })
      .catch(fail)
  }

  const handleToggleGit = (enabled: boolean) => {
    setError('')
    setSkillGitUpdatesEnabled(enabled)
      .then(() => setGitEnabled(enabled))
      .catch(fail)
  }

  const handleGitAction = (itemKey: string, action: 'fetch' | 'checkout') => {
    if (!selected) return
    setError('')
    runSkillControlledUpdate(selected.id, itemKey, action)
      .then((rec) => {
        showMessage(`${rec.action}: ${rec.status} · ${rec.detail}`)
        refreshS3(selected.id)
      })
      .catch((e: unknown) => { fail(e); refreshS3(selected.id) })
  }

  const handleSaveProgress = (itemKey: string) => {
    if (!selected) return
    setError('')
    setSkillApprovalItem(selected.id, itemKey, progressDraft[itemKey] ?? 'pending', '', '')
      .then((rows) => {
        setProgress(rows)
        return resumeSkillApproval(selected.id)
      })
      .then(setResume)
      .catch(fail)
  }

  const handleInbox = () => {
    if (!selected || !inboxProjectID) return
    setError('')
    sendSkillReportToInbox(selected.id, inboxProjectID)
      .then(() => showMessage(t('settings.skillsReportInboxAdded')))
      .catch(fail)
  }

  const scriptSkills = skills.filter((r) => r.enabled && r.allow_scripts)

  return (
    <div className={s.panel}>
      <strong>{t('settings.skillsPlanTitle')}</strong>
      <p className="form-hint">{t('settings.skillsPlanDesc')}</p>

      <label className={s.check}>
        <input type="checkbox" checked={gitEnabled} onChange={(e) => handleToggleGit(e.target.checked)} />
        {t('settings.skillsGitUpdates')}
      </label>

      <div className={s.formGrid}>
        <div className={s.field}>
          <label className={s.fieldLabel} htmlFor="skill-plan-skill">{t('settings.skillsPlanSkill')}</label>
          <select id="skill-plan-skill" className="form-select" value={skill} onChange={(e) => setSkill(e.target.value)} aria-label={t('settings.skillsPlanSkill')}>
            <option value="">{t('settings.skillsPlanSkill')}</option>
            {scriptSkills.map((r) => <option key={r.name} value={r.name}>{r.name}</option>)}
          </select>
        </div>
        <div className={s.field}>
          <label className={s.fieldLabel} htmlFor="skill-plan-project">{t('settings.skillsPlanProject')}</label>
          <input
            id="skill-plan-project"
            type="text" className="form-input" value={project} onChange={(e) => setProject(e.target.value)}
            placeholder={t('settings.skillsPlanProject')} aria-label={t('settings.skillsPlanProject')}
          />
        </div>
        <div className={`${s.field} ${s.fieldWide}`}>
          <label className={s.fieldLabel} htmlFor="skill-plan-workbook">{t('settings.skillsPlanWorkbook')}</label>
          <div className={s.fieldRow}>
            <input
              id="skill-plan-workbook"
              type="text" className="form-input" value={workbook} onChange={(e) => setWorkbook(e.target.value)}
              placeholder={t('settings.skillsPlanWorkbook')} aria-label={t('settings.skillsPlanWorkbook')}
            />
            {isDesktopRuntime() && (
              <button
                type="button" className="btn btn-secondary btn-sm" disabled={picking !== ''}
                onClick={() => handlePick('workbook')} aria-label={t('settings.skillsPickFile')}
              >
                {t('settings.skillsBrowse')}
              </button>
            )}
          </div>
        </div>
        <div className={`${s.field} ${s.fieldWide}`}>
          <label className={s.fieldLabel} htmlFor="skill-plan-workspace">{t('settings.skillsPlanWorkspace')}</label>
          <div className={s.fieldRow}>
            <input
              id="skill-plan-workspace"
              type="text" className="form-input" value={workspace} onChange={(e) => setWorkspace(e.target.value)}
              placeholder={t('settings.skillsPlanWorkspace')} aria-label={t('settings.skillsPlanWorkspace')}
            />
            {isDesktopRuntime() && (
              <button
                type="button" className="btn btn-secondary btn-sm" disabled={picking !== ''}
                onClick={() => handlePick('workspace')} aria-label={t('settings.skillsPickDir')}
              >
                {t('settings.skillsBrowse')}
              </button>
            )}
          </div>
        </div>
      </div>
      <div className={s.panelRow}>
        <button
          type="button" className="btn btn-primary btn-sm" onClick={handlePrepare}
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
            <select id="skill-plan-select" className="form-select" value={selectedID} onChange={(e) => {
              pickPlan(plans, Number(e.target.value))
              setReport(null)
            }}>
              {plans.map((p) => (
                <option key={p.id} value={p.id}>#{p.id} · {p.title} · {p.status}</option>
              ))}
            </select>
          </div>

          {selected && plan && (
            <div className={s.planCard}>
              <div className={s.meta}>
                #{selected.id} · {plan.project} · {plan.sheet} · SHA256 {selected.plan_sha256.slice(0, 16)}
              </div>

              <div className={s.tableWrap}>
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
                            type="text" className="form-input" value={branches[r.repo] ?? ''}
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
              </div>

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
                      {gitEnabled && plan.repositories.filter((r) => r.git_exists).map((r) => (
                        <div className={s.panelRow} key={r.repo}>
                          <span className={s.meta}>{r.repo}</span>
                          <button type="button" className="btn btn-secondary btn-sm" onClick={() => handleGitAction(r.repo, 'fetch')}>
                            {t('settings.skillsGitFetch')}
                          </button>
                          <button type="button" className="btn btn-secondary btn-sm" onClick={() => handleGitAction(r.repo, 'checkout')}>
                            {t('settings.skillsGitCheckout')}
                          </button>
                        </div>
                      ))}

                      <strong>{t('settings.skillsProgressTitle')}</strong>
                      {visibleResume && (
                        <div className={s.meta}>
                          {t('settings.skillsProgressResume')}: {visibleResume.reviewed}/{visibleResume.total}
                          {visibleResume.blocked.length > 0 ? ` · ${t('settings.skillsProgressBlocked')}: ${visibleResume.blocked.join(', ')}` : ''}
                        </div>
                      )}
                      {visibleProgress.map((p) => (
                        <div className={s.panelRow} key={p.item_key}>
                          <span className={s.meta}>{p.item_key} · {p.status}</span>
                          <select
                            className="form-select"
                            value={progressDraft[p.item_key] ?? p.status}
                            onChange={(e) => setProgressDraft((prev) => ({
                              ...prev, [p.item_key]: e.target.value,
                            }))}
                            aria-label={`${t('settings.skillsProgressStatus')} ${p.item_key}`}
                          >
                            {reviewStatuses.map((status) => (
                              <option key={status} value={status}>{t(`settings.skillsProgress${status[0].toUpperCase()}${status.slice(1)}`)}</option>
                            ))}
                          </select>
                          <button type="button" className="btn btn-secondary btn-sm" onClick={() => handleSaveProgress(p.item_key)}>
                            {t('settings.skillsProgressSave')}
                          </button>
                        </div>
                      ))}
                      {visibleAudit.length > 0 && (
                        <div className={s.meta}>
                          {t('settings.skillsGitAudit')}: {visibleAudit.map((a) => `${a.action}=${a.status}`).join(' · ')}
                        </div>
                      )}

                      <div className={s.field}>
                        <label className={s.fieldLabel} htmlFor="skill-report-findings">{t('settings.skillsReportFindings')}</label>
                        <textarea
                          id="skill-report-findings"
                          className="form-input"
                          rows={4} value={findings} onChange={(e) => setFindings(e.target.value)}
                          placeholder={t('settings.skillsReportFindings')} aria-label={t('settings.skillsReportFindings')}
                        />
                      </div>
                      <div className={s.field}>
                        <label className={s.fieldLabel} htmlFor="skill-report-coverage">{t('settings.skillsReportCoverage')}</label>
                        <textarea
                          id="skill-report-coverage"
                          className="form-input"
                          rows={2} value={coverage} onChange={(e) => setCoverage(e.target.value)}
                          placeholder={t('settings.skillsReportCoverage')} aria-label={t('settings.skillsReportCoverage')}
                        />
                      </div>
                      <div className={s.field}>
                        <label className={s.fieldLabel} htmlFor="skill-report-facts">{t('settings.skillsReportFacts')}</label>
                        <textarea
                          id="skill-report-facts"
                          className="form-input"
                          rows={2} value={itemFacts} onChange={(e) => setItemFacts(e.target.value)}
                          placeholder={t('settings.skillsReportFacts')} aria-label={t('settings.skillsReportFacts')}
                        />
                      </div>
                      <div className={s.panelRow}>
                        <button type="button" className="btn btn-primary btn-sm" onClick={handleReport}>
                          {t('settings.skillsReportWrite')}
                        </button>
                        <select
                          className="form-select"
                          value={inboxProjectID} onChange={(e) => setInboxProjectID(Number(e.target.value))}
                          aria-label={t('settings.skillsReportInboxProject')}
                        >
                          {projects.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                        </select>
                        <button
                          type="button" className="btn btn-secondary btn-sm"
                          disabled={!report || !inboxProjectID} onClick={handleInbox}
                        >
                          {t('settings.skillsReportInbox')}
                        </button>
                      </div>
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
