import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  importSkillZip, installLocalSkill, isDesktopRuntime, listLocalSkills, listSkillFiles,
  listSkillRuns, listSkills, runSkillScript, setSkillScriptsAllowed, skillBulkAction,
  toggleSkill, uninstallSkill, type LocalSkillCandidate, type SkillRecord, type SkillRunRecord, type SkillRunResult,
} from '../../api/client'
import s from './SkillsTab.module.css'
import SkillCleanupPanel from './SkillCleanupPanel'
import SkillPlanPanel from './SkillPlanPanel'

interface Props {
  showMessage: (msg: string) => void
}

type Filter = 'all' | 'enabled' | 'disabled' | 'scripts'

// Splits a command-line-style argument string into argv without a shell.
function splitArgs(line: string): string[] {
  const out: string[] = []
  const re = /"([^"]*)"|'([^']*)'|(\S+)/g
  for (const m of line.matchAll(re)) out.push(m[1] ?? m[2] ?? m[3] ?? '')
  return out
}

// Descriptions come from third-party SKILL.md frontmatter, which may carry
// markdown the list view cannot render. Strip the common inline constructs
// ([text](url) -> text, `code`, **bold**) so symbols like `**`, backticks and
// empty pipes do not show through as raw punctuation.
function cleanMarkdown(src: string): string {
  return src
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\[[^\]]*\]/g, '$1')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/\*\*([^*]+)\*\*/g, '$1')
    .replace(/^\s*\|+\s*$/gm, '')
    .replace(/\s+/g, ' ')
    .trim()
}

// Destructive actions arm with a two-click confirm instead of window.confirm:
// the desktop WebView never shows JS dialogs (Wails does not implement
// WKWebView's dialog delegate), so window.confirm always returns false and the
// action would silently never fire. First click swaps the label to a confirm
// one; the second click within the window fires it.
const ARM_RESET_MS = 2500

export default function SkillsTab({ showMessage }: Props) {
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
  const [selected, setSelected] = useState<string[]>([])
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useState<Filter>('all')
  const [armed, setArmed] = useState('')
  const [localCandidates, setLocalCandidates] = useState<LocalSkillCandidate[]>([])
  const [discovering, setDiscovering] = useState(false)
  const [discovered, setDiscovered] = useState(false)
  const [localQuery, setLocalQuery] = useState('')
  const [hideInstalled, setHideInstalled] = useState(false)
  const armTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const desktop = isDesktopRuntime()

  const fail = (e: unknown) => setError(e instanceof Error ? e.message : String(e))

  const armConfirm = (key: string, fn: () => void) => {
    if (armed === key) {
      setArmed('')
      if (armTimer.current) clearTimeout(armTimer.current)
      fn()
      return
    }
    setArmed(key)
    if (armTimer.current) clearTimeout(armTimer.current)
    armTimer.current = setTimeout(() => setArmed(''), ARM_RESET_MS)
  }

  useEffect(() => () => { if (armTimer.current) clearTimeout(armTimer.current) }, [])

  const load = useCallback(() => {
    Promise.all([listSkills(), listSkillRuns(8)])
      .then(([all, recent]) => {
        setSkills(all)
        setRuns(recent)
        setSelected((prev) => prev.filter((n) => all.some((r) => r.name === n)))
      })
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

  const handleScanLocal = () => {
    setError('')
    setDiscovering(true)
    listLocalSkills()
      .then((candidates) => {
        setLocalCandidates(candidates)
        setDiscovered(true)
      })
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
      .finally(() => setDiscovering(false))
  }

  const handleInstallLocal = (candidate: LocalSkillCandidate) => {
    setError('')
    setBusy(true)
    installLocalSkill(candidate.source_path)
      .then((rec) => {
        showMessage(t('settings.skillsImported', { name: rec.name }))
        setLocalCandidates((prev) => prev.map((c) =>
          c.name === candidate.name ? { ...c, installed: true } : c))
        load()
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
    if (rec.allow_scripts) {
      setSkillScriptsAllowed(rec.name, false).then(load).catch(fail)
      return
    }
    armConfirm(`scripts:${rec.name}`, () => {
      setSkillScriptsAllowed(rec.name, true).then(load).catch(fail)
    })
  }

  const handleUninstall = (name: string) => {
    setError('')
    armConfirm(`uninstall:${name}`, () => {
      uninstallSkill(name)
        .then(() => {
          showMessage(t('settings.skillsUninstalled', { name }))
          if (expanded === name) { setExpanded(''); setFiles([]) }
          if (runner === name) { setRunner(''); setScript(''); setResult(null) }
          load()
        })
        .catch(fail)
    })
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

  const toggleSelect = (name: string) => {
    setSelected((prev) => prev.includes(name) ? prev.filter((n) => n !== name) : [...prev, name])
  }

  const visible = skills.filter((r) => {
    if (filter === 'enabled' && !r.enabled) return false
    if (filter === 'disabled' && r.enabled) return false
    if (filter === 'scripts' && !r.allow_scripts) return false
    if (query.trim()) {
      const q = query.trim().toLowerCase()
      return (r.name + ' ' + r.description).toLowerCase().includes(q)
    }
    return true
  })
  const allVisibleSelected = visible.length > 0 && visible.every((r) => selected.includes(r.name))

  const localVisible = localCandidates
    .filter((c) => !hideInstalled || !c.installed)
    .filter((c) => {
      if (!localQuery.trim()) return true
      const q = localQuery.trim().toLowerCase()
      return (c.name + ' ' + (c.description ?? '')).toLowerCase().includes(q)
    })
    .slice()
    .sort((a, b) => Number(a.installed) - Number(b.installed))
  const localInstalledCount = localCandidates.filter((c) => c.installed).length

  const runBulk = (action: 'enable' | 'disable' | 'revoke_scripts' | 'cleanup') => {
    setBusy(true)
    skillBulkAction(action, selected)
      .then((res) => {
        showMessage(t('settings.skillsBulkDone', {
          count: res.succeeded.length, failed: Object.keys(res.failed).length,
        }))
        setSelected([])
        if (expanded && res.succeeded.includes(expanded)) { setExpanded(''); setFiles([]) }
        if (runner && res.succeeded.includes(runner)) { setRunner(''); setScript(''); setResult(null) }
        load()
      })
      .catch(fail)
      .finally(() => setBusy(false))
  }

  const handleBulk = (action: 'enable' | 'disable' | 'revoke_scripts' | 'cleanup') => {
    if (selected.length === 0) return
    setError('')
    if (action === 'cleanup') {
      armConfirm('bulk-cleanup', () => runBulk(action))
      return
    }
    runBulk(action)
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

  const lastUsed = (rec: SkillRecord) => rec.last_used_at
    ? t('settings.skillsLastUsed', { at: rec.last_used_at.slice(0, 16).replace('T', ' ') })
    : t('settings.skillsNeverUsed')

  return (
    // A tab of its own, so it is a top-level settings card rather than a
    // group inside the plugins card. The nav item already names the section,
    // so there is no heading here — only the paragraph that says what the
    // section is for.
    <div className="settings-section">
      <p className="section-desc">{t('settings.skillsDesc')}</p>

      <div className={s.toolbar}>
        <div className={s.toolbarLeft}>
          <button
            type="button" className="btn btn-primary btn-sm"
            onClick={handleImport} disabled={!desktop || busy}
          >
            {busy ? t('settings.skillsImporting') : t('settings.skillsImport')}
          </button>
          {!desktop && <p className="form-hint">{t('settings.skillsDesktopOnly')}</p>}
        </div>
        <div className={s.toolbarRight}>
          <input
            type="text" className="search-input" value={query} onChange={(e) => setQuery(e.target.value)}
            placeholder={t('settings.skillsSearch')} aria-label={t('settings.skillsSearch')}
          />
          <select className="form-select" value={filter} onChange={(e) => setFilter(e.target.value as Filter)}
            aria-label={t('settings.skillsFilter')}>
            <option value="all">{t('settings.skillsFilterAll')}</option>
            <option value="enabled">{t('settings.skillsFilterEnabled')}</option>
            <option value="disabled">{t('settings.skillsFilterDisabled')}</option>
            <option value="scripts">{t('settings.skillsFilterScripts')}</option>
          </select>
        </div>
      </div>

      {error && <p className={s.errorText} role="alert">{error}</p>}
      {skills.length === 0 ? (
        <p className="form-hint">{t('settings.skillsEmpty')}</p>
      ) : (
        <>
          {selected.length > 0 && (
            <div className={s.selectionBar}>
              <strong>{t('settings.skillsSelected', { count: selected.length })}</strong>
              <button type="button" className="btn btn-secondary btn-sm" onClick={() => setSelected([])}>
                {t('settings.skillsClearSelection')}
              </button>
              <button type="button" className="btn btn-secondary btn-sm" disabled={busy} onClick={() => handleBulk('enable')}>
                {t('settings.skillsBulkEnable')}
              </button>
              <button type="button" className="btn btn-secondary btn-sm" disabled={busy} onClick={() => handleBulk('disable')}>
                {t('settings.skillsBulkDisable')}
              </button>
              <button type="button" className="btn btn-secondary btn-sm" disabled={busy} onClick={() => handleBulk('revoke_scripts')}>
                {t('settings.skillsBulkRevokeScripts')}
              </button>
              <button
                type="button" className="btn btn-danger btn-sm" disabled={busy}
                onClick={() => handleBulk('cleanup')}
              >
                {armed === 'bulk-cleanup'
                  ? t('settings.skillsBulkCleanupArm')
                  : t('settings.skillsBulkCleanup')}
              </button>
              {armed === 'bulk-cleanup' && (
                <p className="form-hint" role="alert">
                  {t('settings.skillsBulkCleanupConfirm', { count: selected.length })}
                </p>
              )}
            </div>
          )}
          <ul className={s.list}>
            {visible.length > 0 && (
              <li className={s.item}>
                <label className={s.check}>
                  <input
                    type="checkbox" className={s.rowCheck} checked={allVisibleSelected}
                    onChange={() => setSelected(allVisibleSelected
                      ? selected.filter((n) => !visible.some((r) => r.name === n))
                      : Array.from(new Set([...selected, ...visible.map((r) => r.name)])))}
                  />
                  {t('settings.skillsSelectAll')}
                </label>
              </li>
            )}
            {visible.map((rec) => (
              <li key={rec.name} className={s.item}>
                <div className={s.rowMain}>
                  <input
                    type="checkbox" className={s.rowCheck}
                    checked={selected.includes(rec.name)}
                    onChange={() => toggleSelect(rec.name)}
                    aria-label={`${t('settings.skillsSelectSkill')} ${rec.name}`}
                  />
                  <div className={s.rowBody}>
                    <div className={s.rowBadges}>
                      <strong>{rec.name}</strong>
                      {rec.version && <span className={s.meta}>{rec.version}</span>}
                      <span className={`${s.badge} ${rec.enabled ? s.badgeOn : ''}`}>
                        {rec.enabled ? t('settings.skillsEnable') : t('settings.skillsDisable')}
                      </span>
                      <span className={`${s.badge} ${rec.allow_scripts ? s.badgeOn : ''}`}>
                        {rec.allow_scripts ? t('settings.skillsScriptAllow') : t('settings.skillsScriptForbid')}
                      </span>
                    </div>
                    {rec.description && <div className={s.desc}>{cleanMarkdown(rec.description)}</div>}
                    <div className={s.meta}>SHA256 {rec.sha256.slice(0, 12)} · {lastUsed(rec)}</div>
                    <div className={s.rowActions}>
                      <button type="button" className="btn btn-secondary btn-sm" onClick={() => handleToggle(rec)}>
                        {rec.enabled ? t('settings.skillsDisable') : t('settings.skillsEnable')}
                      </button>
                      <button type="button" className="btn btn-secondary btn-sm" onClick={() => handleToggleScripts(rec)}>
                        {rec.allow_scripts
                          ? t('settings.skillsScriptRevoke')
                          : armed === `scripts:${rec.name}`
                            ? t('settings.skillsScriptArm')
                            : t('settings.skillsScriptGrant')}
                      </button>
                      <button type="button" className="btn btn-secondary btn-sm" onClick={() => handleViewFiles(rec)}>
                        {expanded === rec.name ? t('settings.skillsFilesHide') : t('settings.skillsFiles')}
                      </button>
                      <button
                        type="button" className="btn btn-danger btn-sm"
                        onClick={() => handleUninstall(rec.name)}
                      >
                        {armed === `uninstall:${rec.name}`
                          ? t('settings.skillsUninstallArm')
                          : t('settings.skillsUninstall')}
                      </button>
                    </div>
                    {armed === `scripts:${rec.name}` && (
                      <p className="form-hint" role="alert">
                        {t('settings.skillsScriptConfirm', { name: rec.name })}
                      </p>
                    )}
                    {armed === `uninstall:${rec.name}` && (
                      <p className="form-hint" role="alert">
                        {t('settings.skillsUninstallConfirm', { name: rec.name })}
                      </p>
                    )}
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
        </>
      )}

      {active && active.allow_scripts && (
        <div className={s.panel}>
          <strong>{t('settings.skillsRunPanel')} · {active.name}</strong>
          <div className={s.formGrid}>
            <div className={s.field}>
              <label className={s.fieldLabel} htmlFor="skill-script-select">{t('settings.skillsRunScript')}</label>
              <select
                id="skill-script-select"
                className="form-select"
                value={script}
                onChange={(e) => { setScript(e.target.value); setResult(null) }}
              >
                {(scripts.length > 0 ? scripts : [script].filter(Boolean)).map((f) => (
                  <option key={f} value={f}>{f}</option>
                ))}
              </select>
            </div>
            <div className={s.field}>
              <label className={s.fieldLabel} htmlFor="skill-script-args">{t('settings.skillsRunArgs')}</label>
              <input
                id="skill-script-args"
                type="text"
                className="form-input"
                value={argsText}
                onChange={(e) => setArgsText(e.target.value)}
                placeholder={t('settings.skillsRunArgs')}
                aria-label={t('settings.skillsRunArgs')}
              />
            </div>
          </div>
          <div className={s.panelRow}>
            <button
              type="button" className="btn btn-primary btn-sm"
              onClick={handleRun} disabled={!script || running}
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

      <details className={s.collapsible} open>
        <summary>{t('settings.skillsLocalSection')}</summary>
        <div className={s.toolbar}>
          <div className={s.toolbarLeft}>
            <button
              type="button" className="btn btn-secondary btn-sm"
              onClick={handleScanLocal} disabled={!desktop || discovering}
            >
              {discovering ? t('settings.skillsLocalScanning') : t('settings.skillsLocalScan')}
            </button>
            {!desktop && <p className="form-hint">{t('settings.skillsDesktopOnly')}</p>}
          </div>
        </div>
        {discovered && (
          localCandidates.length === 0 ? (
            <p className="form-hint">{t('settings.skillsLocalEmpty')}</p>
          ) : (
            <>
              <div className={s.localBar}>
                <input
                  type="text" className="search-input"
                  value={localQuery} onChange={(e) => setLocalQuery(e.target.value)}
                  placeholder={t('settings.skillsLocalSearch')}
                  aria-label={t('settings.skillsLocalSearch')}
                />
                <label className={s.check}>
                  <input
                    type="checkbox" checked={hideInstalled}
                    onChange={(e) => setHideInstalled(e.target.checked)}
                  />
                  {t('settings.skillsLocalHideInstalled')}
                </label>
                <span className={s.localCount}>
                  {t('settings.skillsLocalCount', { total: localCandidates.length, installed: localInstalledCount })}
                </span>
              </div>
              <p className="form-hint">{t('settings.skillsLocalNotice')}</p>
              <ul className={s.list}>
                {localVisible.map((c) => (
                  <li key={c.name} className={s.item}>
                    <div className={s.rowMain}>
                      <div className={s.rowBody}>
                        <div className={s.rowBadges}>
                          <strong>{c.name}</strong>
                          {c.version && <span className={s.meta}>v{c.version}</span>}
                          <span className={s.sourceTag}>{c.source}</span>
                          {c.installed && (
                            <span className={`${s.badge} ${s.badgeOn}`}>{t('settings.skillsLocalInstalled')}</span>
                          )}
                        </div>
                        {c.description && <div className={s.desc}>{cleanMarkdown(c.description)}</div>}
                        <div className={s.rowActions}>
                          <button
                            type="button" className="btn btn-primary btn-sm"
                            disabled={c.installed || busy}
                            onClick={() => handleInstallLocal(c)}
                          >
                            {busy ? t('settings.skillsImporting') : t('settings.skillsLocalInstall')}
                          </button>
                        </div>
                      </div>
                    </div>
                  </li>
                ))}
              </ul>
            </>
          )
        )}
      </details>

      <SkillCleanupPanel showMessage={showMessage} onChanged={load} />

      <details className={s.collapsible} open>
        <summary>{t('settings.skillsPlanSection')}</summary>
        <SkillPlanPanel skills={skills} showMessage={showMessage} />
      </details>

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
    </div>
  )
}
