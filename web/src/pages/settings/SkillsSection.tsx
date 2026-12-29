import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  importSkillZip, isDesktopRuntime, listSkillFiles, listSkillRuns, listSkills,
  runSkillScript, setSkillScriptsAllowed, toggleSkill, uninstallSkill,
  type SkillRecord, type SkillRunRecord, type SkillRunResult,
} from '../../api/client'
import s from './SkillsSection.module.css'
import SkillPlanPanel from './SkillPlanPanel'

interface Props {
  showMessage: (msg: string) => void
}

// Splits a command-line-style argument string into argv without a shell.
function splitArgs(line: string): string[] {
  const out: string[] = []
  const re = /"([^"]*)"|'([^']*)'|(\S+)/g
  for (const m of line.matchAll(re)) out.push(m[1] ?? m[2] ?? m[3] ?? '')
  return out
}

export default function SkillsSection({ showMessage }: Props) {
  const { t } = useTranslation()
  const [skills, setSkills] = useState<SkillRecord[]>([])
  const [runs, setRuns] = useState<SkillRunRecord[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [expanded, setExpanded] = useState('')
  const [files, setFiles] = useState<string[]>([])
  const [runner, setRunner] = useState('')
  const [script, setScript] = useState('')
  const [argsText, setArgsText] = useState('')
  const [running, setRunning] = useState(false)
  const [result, setResult] = useState<SkillRunResult | null>(null)
  const desktop = isDesktopRuntime()

  const load = useCallback(() => {
    Promise.all([listSkills(), listSkillRuns(8)])
      .then(([all, recent]) => { setSkills(all); setRuns(recent) })
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
  }, [])

  useEffect(() => { load() }, [load])

  const handleImport = () => {
    setError('')
    setBusy(true)
    importSkillZip()
      .then((rec) => {
        if (rec) {
          showMessage(t('settings.skillsImported', { name: rec.name }))
          load()
        }
      })
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
      .finally(() => setBusy(false))
  }

  const handleToggle = (rec: SkillRecord) => {
    setError('')
    toggleSkill(rec.name, !rec.enabled)
      .then(load)
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
  }

  const handleToggleScripts = (rec: SkillRecord) => {
    setError('')
    if (!rec.allow_scripts && !window.confirm(t('settings.skillsScriptConfirm', { name: rec.name }))) return
    setSkillScriptsAllowed(rec.name, !rec.allow_scripts)
      .then(load)
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
  }

  const handleUninstall = (name: string) => {
    setError('')
    uninstallSkill(name)
      .then(() => {
        showMessage(t('settings.skillsUninstalled', { name }))
        if (expanded === name) { setExpanded(''); setFiles([]) }
        if (runner === name) { setRunner(''); setScript(''); setResult(null) }
        load()
      })
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
  }

  const handleViewFiles = (rec: SkillRecord) => {
    setError('')
    if (expanded === rec.name) {
      setExpanded('')
      setFiles([])
      return
    }
    setExpanded(rec.name)
    listSkillFiles(rec.name)
      .then(setFiles)
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
  }

  const handlePickScript = (name: string, file: string) => {
    setRunner(name)
    setScript(file)
    setResult(null)
    setError('')
  }

  const active = skills.find((r) => r.name === runner)
  const scripts = files.filter((f) => f.startsWith('scripts/') && f.endsWith('.py'))

  const handleRun = () => {
    setError('')
    setRunning(true)
    setResult(null)
    runSkillScript(runner, script, splitArgs(argsText))
      .then(setResult)
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
      .finally(() => {
        setRunning(false)
        load()
      })
  }

  return (
    <section className="settings-group">
      <h3 className="settings-group-title">{t('settings.groupSkills')}</h3>
      <p className="form-hint">{t('settings.skillsDesc')}</p>
      <div className="form-group">
        <button
          type="button"
          className="btn btn-secondary btn-sm"
          onClick={handleImport}
          disabled={!desktop || busy}
        >
          {busy ? t('settings.skillsImporting') : t('settings.skillsImport')}
        </button>
        {!desktop && <p className="form-hint">{t('settings.skillsDesktopOnly')}</p>}
      </div>
      {error && <p className="form-hint" role="alert">{error}</p>}
      {skills.length === 0 ? (
        <p className="form-hint">{t('settings.skillsEmpty')}</p>
      ) : (
        <ul className={s.list}>
          {skills.map((rec) => (
            <li key={rec.name} className={s.item}>
              <div className={s.row}>
                <div className={s.info}>
                  <div className={s.title}>
                    <span>{rec.name}</span>
                    {rec.version && <span className={s.meta}>{rec.version}</span>}
                    <span className={`${s.badge} ${rec.allow_scripts ? s.badgeOn : ''}`}>
                      {rec.allow_scripts ? t('settings.skillsScriptAllow') : t('settings.skillsScriptForbid')}
                    </span>
                  </div>
                  {rec.description && <span className={s.desc}>{rec.description}</span>}
                  <span className={s.meta}>SHA256 {rec.sha256.slice(0, 12)}</span>
                </div>
                <div className={s.actions}>
                  <button type="button" className="btn btn-secondary btn-sm" onClick={() => handleToggle(rec)}>
                    {rec.enabled ? t('settings.skillsDisable') : t('settings.skillsEnable')}
                  </button>
                  <button type="button" className="btn btn-secondary btn-sm" onClick={() => handleToggleScripts(rec)}>
                    {rec.allow_scripts ? t('settings.skillsScriptRevoke') : t('settings.skillsScriptGrant')}
                  </button>
                  <button type="button" className="btn btn-secondary btn-sm" onClick={() => handleViewFiles(rec)}>
                    {expanded === rec.name ? t('settings.skillsFilesHide') : t('settings.skillsFiles')}
                  </button>
                  <button type="button" className="btn btn-secondary btn-sm" onClick={() => handleUninstall(rec.name)}>
                    {t('settings.skillsUninstall')}
                  </button>
                </div>
              </div>
              {expanded === rec.name && (
                <div className={s.files}>
                  {files.map((f) => (
                    f.startsWith('scripts/') && f.endsWith('.py') ? (
                      <button key={f} type="button" className={s.fileBtn} onClick={() => handlePickScript(rec.name, f)}>
                        {f}
                      </button>
                    ) : <span key={f}>{f}</span>
                  ))}
                </div>
              )}
            </li>
          ))}
        </ul>
      )}

      {active && active.allow_scripts && (
        <div className={s.panel}>
          <strong>{t('settings.skillsRunPanel')} · {active.name}</strong>
          <div className={s.panelRow}>
            <label className="form-hint" htmlFor="skill-script-select">{t('settings.skillsRunScript')}</label>
            <select
              id="skill-script-select"
              value={script}
              onChange={(e) => { setScript(e.target.value); setResult(null) }}
            >
              {(scripts.length > 0 ? scripts : [script].filter(Boolean)).map((f) => (
                <option key={f} value={f}>{f}</option>
              ))}
            </select>
          </div>
          <input
            type="text"
            value={argsText}
            onChange={(e) => setArgsText(e.target.value)}
            placeholder={t('settings.skillsRunArgs')}
            aria-label={t('settings.skillsRunArgs')}
          />
          <div className={s.panelRow}>
            <button
              type="button"
              className="btn btn-primary btn-sm"
              onClick={handleRun}
              disabled={!script || running}
            >
              {running ? t('settings.skillsRunning') : t('settings.skillsRun')}
            </button>
            {scripts.length === 0 && <span className="form-hint">{t('settings.skillsNoScripts')}</span>}
          </div>
          {result && (
            <>
              <p className="form-hint">
                {t('settings.skillsRunResult', { code: result.exit_code, ms: result.duration_ms })}
              </p>
              <pre className={s.output}>{result.stdout || result.stderr}</pre>
            </>
          )}
        </div>
      )}
      {active && !active.allow_scripts && (
        <p className="form-hint">{t('settings.skillsRunNeedPermission')}</p>
      )}

      <SkillPlanPanel skills={skills} showMessage={showMessage} />

      <div className={s.audit}>
        <h4 className="settings-group-title">{t('settings.skillsRunAudit')}</h4>
        {runs.length === 0 ? (
          <p className="form-hint">{t('settings.skillsRunAuditEmpty')}</p>
        ) : runs.map((r) => (
          <div key={r.id} className={s.auditRow}>
            <strong>{r.skill}</strong>
            <span>{r.script}</span>
            <span>exit {r.exit_code}</span>
            <span>{r.duration_ms}ms</span>
            <span>{r.created_at}</span>
          </div>
        ))}
      </div>
    </section>
  )
}
