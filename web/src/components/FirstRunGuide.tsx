import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { getConfig } from '../api/client'
import s from './FirstRunGuide.module.css'

export const ONBOARD_DONE_KEY = 'repotory:onboarding-done'
export const ONBOARD_SCENARIO_KEY = 'repotory:onboarding-scenario'
const ONBOARD_OPEN_EVENT = 'cinder:onboarding-open'

type Scenario = 'code' | 'notes' | 'explore'
const SCENARIOS: Scenario[] = ['code', 'notes', 'explore']

function readStored(key: string): string | null {
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

function store(key: string, value: string) {
  try {
    localStorage.setItem(key, value)
  } catch {
    // A guide that forgets it was seen is a minor annoyance, not an error.
  }
}

/** Reopen the guide from anywhere (Settings → Updates → 新手引导). */
export function openFirstRunGuide() {
  window.dispatchEvent(new CustomEvent(ONBOARD_OPEN_EVENT))
}

/**
 * Three-step guide. It never blocks the workbench: every step can be
 * skipped, and the choices only reorder the suggested first action — no new
 * backend state is involved.
 *
 * The guide does NOT open on launch anymore. An automatic modal on startup
 * overlays the workbench before the user has done anything, which reads as a
 * flicker; the entry point lives in Settings → Updates, where users looking
 * for help tend to land. The guide is opened on demand through
 * `openFirstRunGuide()`.
 */
export default function FirstRunGuide() {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [step, setStep] = useState(0)
  const [scenario, setScenario] = useState<Scenario | null>(() => {
    const stored = readStored(ONBOARD_SCENARIO_KEY)
    return SCENARIOS.includes(stored as Scenario) ? stored as Scenario : null
  })
  const [aiReady, setAiReady] = useState<boolean | null>(null)

  const finish = () => {
    store(ONBOARD_DONE_KEY, '1')
    setOpen(false)
  }

  useEffect(() => {
    const reopen = () => {
      setStep(0)
      setAiReady(null)
      setOpen(true)
    }
    window.addEventListener(ONBOARD_OPEN_EVENT, reopen)
    return () => window.removeEventListener(ONBOARD_OPEN_EVENT, reopen)
  }, [])

  // Only step 2 needs the config — a first paint must not add an RPC call.
  useEffect(() => {
    if (step !== 1 || aiReady !== null) return
    getConfig()
      .then(config => setAiReady(!!(config.config?.ai_chat_base_url && config.config?.ai_chat_model)))
      .catch(() => setAiReady(false))
  }, [step, aiReady])

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') finish()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open])

  const choose = (key: Scenario) => {
    setScenario(key)
    store(ONBOARD_SCENARIO_KEY, key)
  }

  // Explore users start from a question; note-takers from a project; code
  // users from scan roots. The rest of the suggestions stay the same.
  const firstAction = scenario === 'notes' ? 'project' : scenario === 'code' ? 'scan' : 'ask'
  const actions = [firstAction, ...['ask', 'scan', 'project'].filter(x => x !== firstAction)]

  if (!open) return null

  return (
    <>
      <div className={s.overlay} onClick={finish} />
      <div className={s.dialog} role="dialog" aria-modal="true" aria-label={t('onboarding.title')}>
        <div className={s.head}>
          <div className={s.headText}>
            <span className={s.title}>{t('onboarding.title')}</span>
            <span className={s.hint}>{t(`onboarding.step${step}Hint`)}</span>
          </div>
          <button className={s.close} onClick={finish} aria-label={t('common.close', { defaultValue: 'Close' })}>×</button>
        </div>

        <div className={s.body}>
          {step === 0 && (
            <>
              <h2 className={s.question}>{t('onboarding.scenarioTitle')}</h2>
              <div className={s.scenarios}>
                {SCENARIOS.map(key => (
                  <button
                    key={key}
                    className={`${s.scenario} ${scenario === key ? s.selected : ''}`}
                    aria-pressed={scenario === key}
                    onClick={() => choose(key)}
                  >
                    <strong>{t(`onboarding.scenario.${key}`)}</strong>
                    <span>{t(`onboarding.scenario.${key}Desc`)}</span>
                  </button>
                ))}
              </div>
            </>
          )}

          {step === 1 && (
            <>
              <h2 className={s.question}>{t('onboarding.aiTitle')}</h2>
              <p className={s.desc}>
                {aiReady === null
                  ? t('onboarding.aiChecking')
                  : aiReady
                    ? t('onboarding.aiReady')
                    : t('onboarding.aiMissing')}
              </p>
              {aiReady === false && (
                <Link to="/settings?tab=model" className="btn btn-primary" onClick={finish}>
                  {t('onboarding.aiConfigure')}
                </Link>
              )}
            </>
          )}

          {step === 2 && (
            <>
              <h2 className={s.question}>{t('onboarding.startTitle')}</h2>
              <p className={s.desc}>{t('onboarding.startDesc')}</p>
              <div className={s.actions}>
                {actions.map(key => (
                  <Link
                    key={key}
                    to={key === 'ask' ? '/' : key === 'scan' ? '/settings?tab=workspace' : '/dashboard'}
                    className={s.action}
                    onClick={finish}
                  >
                    <strong>{t(`onboarding.action.${key}`)}</strong>
                    <span>{t(`onboarding.action.${key}Desc`)}</span>
                  </Link>
                ))}
              </div>
            </>
          )}
        </div>

        <div className={s.foot}>
          <span className={s.progress}>{t('onboarding.progress', { current: step + 1, total: 3 })}</span>
          <div className={s.footActions}>
            <button className="btn btn-secondary" onClick={finish}>{t('onboarding.skip')}</button>
            {step < 2 ? (
              <button className="btn btn-primary" onClick={() => setStep(step + 1)} disabled={step === 0 && !scenario}>
                {t('onboarding.next')}
              </button>
            ) : (
              <button className="btn btn-primary" onClick={finish}>{t('onboarding.done')}</button>
            )}
          </div>
        </div>
      </div>
    </>
  )
}
