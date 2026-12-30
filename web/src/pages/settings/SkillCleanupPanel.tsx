import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  cleanupUnusedSkills, getSkillCleanupPolicy, listSkillCleanupLog,
  previewSkillCleanup, setSkillCleanupPolicy,
  type SkillCleanupCandidate, type SkillCleanupLogRecord, type SkillCleanupPolicy,
} from '../../api/client'
import { useConfirmClick } from '../../hooks/useConfirmClick'
import s from './SkillsTab.module.css'

interface Props {
  showMessage: (msg: string) => void
  onChanged: () => void
}

const idleOptions = [7, 14, 30, 60, 90, 180, 365]
const intervalOptions = [1, 6, 12, 24, 48, 72]

function parseWhitelist(text: string): string[] {
  return Array.from(new Set(text.split(/[,\n]+/).map((x) => x.trim()).filter(Boolean)))
}

export default function SkillCleanupPanel({ showMessage, onChanged }: Props) {
  const { t } = useTranslation()
  const [policy, setPolicy] = useState<SkillCleanupPolicy | null>(null)
  const [whitelistText, setWhitelistText] = useState('')
  const [preview, setPreview] = useState<SkillCleanupCandidate[]>([])
  const [log, setLog] = useState<SkillCleanupLogRecord[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const fail = (e: unknown) => setError(e instanceof Error ? e.message : String(e))

  const load = useCallback(() => {
    Promise.all([getSkillCleanupPolicy(), listSkillCleanupLog(8)])
      .then(([p, rows]) => {
        setPolicy(p)
        setWhitelistText(p.whitelist.join('\n'))
        setLog(rows)
      })
      .catch(fail)
  }, [])

  useEffect(() => { load() }, [load])

  const patch = (next: Partial<SkillCleanupPolicy>) => {
    setPolicy((prev) => (prev ? { ...prev, ...next } : prev))
  }

  const handleSave = () => {
    if (!policy) return
    setError('')
    setBusy(true)
    setSkillCleanupPolicy({ ...policy, whitelist: parseWhitelist(whitelistText) })
      .then((saved) => {
        setPolicy(saved)
        setWhitelistText(saved.whitelist.join('\n'))
        showMessage(t('settings.skillsCleanupSaved'))
      })
      .catch(fail)
      .finally(() => setBusy(false))
  }

  const handlePreview = () => {
    setError('')
    previewSkillCleanup()
      .then(setPreview)
      .catch(fail)
  }

  // Two-click confirm instead of window.confirm: the desktop WebView never
  // shows JS dialogs, so window.confirm would always return false and the
  // cleanup would silently never fire.
  const { armed, click } = useConfirmClick(() => {
    if (!policy) return
    setError('')
    setBusy(true)
    cleanupUnusedSkills()
      .then((res) => {
        showMessage(t('settings.skillsCleanupDone', { count: res.cleaned.length, dir: res.trash_dir }))
        setPreview([])
        load()
        onChanged()
      })
      .catch(fail)
      .finally(() => setBusy(false))
  })

  return (
    <div className={s.panel}>
      <strong>{t('settings.skillsCleanupTitle')}</strong>
      <p className="form-hint">{t('settings.skillsCleanupDesc')}</p>

      {error && <p className="form-hint" role="alert">{error}</p>}
      {policy && (
        <>
          <label className={s.check}>
            <input
              type="checkbox" checked={policy.enabled}
              onChange={(e) => patch({ enabled: e.target.checked })}
            />
            {t('settings.skillsCleanupEnable')}
          </label>
          <div className={s.formGrid}>
            <div className={s.field}>
              <label className={s.fieldLabel} htmlFor="skill-cleanup-idle">{t('settings.skillsCleanupIdleDays')}</label>
              <select
                id="skill-cleanup-idle" className="form-select" value={policy.idle_days}
                onChange={(e) => patch({ idle_days: Number(e.target.value) })}
              >
                {idleOptions.map((d) => <option key={d} value={d}>{d}</option>)}
              </select>
            </div>
            <div className={s.field}>
              <label className={s.fieldLabel} htmlFor="skill-cleanup-interval">{t('settings.skillsCleanupInterval')}</label>
              <select
                id="skill-cleanup-interval" className="form-select" value={policy.interval_hours}
                onChange={(e) => patch({ interval_hours: Number(e.target.value) })}
              >
                {intervalOptions.map((h) => <option key={h} value={h}>{h}</option>)}
              </select>
            </div>
            <label className={`${s.check} ${s.fieldWide}`}>
              <input
                type="checkbox" checked={policy.only_disabled}
                onChange={(e) => patch({ only_disabled: e.target.checked })}
              />
              {t('settings.skillsCleanupOnlyDisabled')}
            </label>
            <div className={`${s.field} ${s.fieldWide}`}>
              <label className={s.fieldLabel} htmlFor="skill-cleanup-whitelist">{t('settings.skillsCleanupWhitelist')}</label>
              <textarea
                id="skill-cleanup-whitelist" className="form-input" rows={2} value={whitelistText}
                onChange={(e) => setWhitelistText(e.target.value)}
              />
            </div>
          </div>
          <div className={s.panelRow}>
            <button type="button" className="btn btn-primary btn-sm" disabled={busy} onClick={handleSave}>
              {t('settings.skillsCleanupSave')}
            </button>
            <button type="button" className="btn btn-secondary btn-sm" onClick={handlePreview}>
              {t('settings.skillsCleanupPreview')}
            </button>
            <button
              type="button" className="btn btn-danger btn-sm"
              disabled={busy || preview.length === 0} onClick={click}
            >
              {armed ? t('settings.skillsCleanupArm') : t('settings.skillsCleanupRun')}
            </button>
          </div>
          {armed && (
            <p className="form-hint" role="alert">
              {t('settings.skillsCleanupConfirm', { count: preview.length })}
            </p>
          )}
          {preview.length > 0 && (
            <div className={s.previewList}>
              {preview.map((c) => (
                <div key={c.name} className={s.previewItem}>
                  <strong>{c.name}</strong>
                  <span className={s.meta}>
                    {t('settings.skillsCleanupIdle', { days: c.idle_days })} · {c.reason}
                  </span>
                </div>
              ))}
            </div>
          )}
        </>
      )}

      <h4 className={s.sectionTitle}>{t('settings.skillsCleanupLogTitle')}</h4>
      {log.length === 0 ? (
        <p className="form-hint">{t('settings.skillsCleanupLogEmpty')}</p>
      ) : log.map((r) => (
        <div key={r.id} className={s.auditRow}>
          <strong>{r.skill_name}</strong>
          <span>{t(r.action === 'auto' ? 'settings.skillsCleanupAuto' : 'settings.skillsCleanupManual')}</span>
          <span>{r.reason}</span>
          <span>{r.created_at}</span>
        </div>
      ))}
    </div>
  )
}
