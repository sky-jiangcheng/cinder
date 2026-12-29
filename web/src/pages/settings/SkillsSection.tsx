import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  importSkillZip, isDesktopRuntime, listSkills, toggleSkill, uninstallSkill,
  type SkillRecord,
} from '../../api/client'
import css from './PluginsTab.module.css'

interface Props {
  showMessage: (msg: string) => void
}

export default function SkillsSection({ showMessage }: Props) {
  const { t } = useTranslation()
  const [skills, setSkills] = useState<SkillRecord[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const desktop = isDesktopRuntime()

  const load = useCallback(() => {
    listSkills()
      .then(setSkills)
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

  const handleUninstall = (name: string) => {
    setError('')
    uninstallSkill(name)
      .then(() => {
        showMessage(t('settings.skillsUninstalled', { name }))
        load()
      })
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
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
        <ul className={css.pluginList}>
          {skills.map((rec) => (
            <li key={rec.name} className={css.pluginItem}>
              <div className={css.pluginInfo}>
                <div className={css.pluginTop}>
                  <span className={css.pluginName}>{rec.name}</span>
                  {rec.version && <span className={css.pluginDetail}>{rec.version}</span>}
                </div>
                {rec.description && <span className={css.pluginDetail}>{rec.description}</span>}
              </div>
              <div className={css.pluginActions}>
                <button type="button" className="btn btn-secondary btn-sm" onClick={() => handleToggle(rec)}>
                  {rec.enabled ? t('settings.skillsDisable') : t('settings.skillsEnable')}
                </button>
                <button type="button" className="btn btn-secondary btn-sm" onClick={() => handleUninstall(rec.name)}>
                  {t('settings.skillsUninstall')}
                </button>
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
