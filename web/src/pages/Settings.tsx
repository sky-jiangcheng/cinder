import { useState, useEffect, useRef, useCallback } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import Icon from '../components/Icon'
import { getConfig, reviewNotifyCount, type AppConfig } from '../api/client'
import { getStoredTheme, type ThemeMode } from '../utils/theme'
import ScanRootsTab from './settings/ScanRootsTab'
import StandardsTab from './settings/StandardsTab'
import AiTab from './settings/AiTab'
import AuthorsTab from './settings/AuthorsTab'
import AppearanceTab from './settings/AppearanceTab'
import PluginsTab from './settings/PluginsTab'
import SkillsTab from './settings/SkillsTab'
import ActionsTab from './settings/ActionsTab'
import UpdatesTab from './settings/UpdatesTab'
import ReviewTab from './settings/ReviewTab'
import ErrorBanner from '../components/ErrorBanner'
import PageShell from '../components/PageShell'
import s from './Settings.module.css'

type TabKey = 'workspace' | 'appearance' | 'memory' | 'skills' | 'model' | 'review' | 'actions' | 'updates'
const TAB_KEYS: TabKey[] = ['workspace', 'appearance', 'memory', 'skills', 'model', 'review', 'actions', 'updates']

// Old links (?tab=scan|standards|authors|plugins|ai) keep landing on the
// merged section instead of silently resetting to the first tab.
const LEGACY_TABS: Record<string, TabKey> = {
  scan: 'workspace', standards: 'workspace', authors: 'workspace',
  plugins: 'memory', ai: 'model',
}

const isTabKey = (v: string | null): v is TabKey => !!v && (TAB_KEYS as string[]).includes(v)

function Settings() {
  const { t } = useTranslation()
  const [searchParams, setSearchParams] = useSearchParams()
  const [data, setData] = useState<AppConfig | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [themeMode, setThemeMode] = useState<ThemeMode>('system')
  const [message, setMessage] = useState('')
  const [reviewDot, setReviewDot] = useState(0)
  const timerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)

  // The active tab lives in the URL (?tab=…) so a reload, a bookmark or a
  // shared link lands on the same section instead of silently resetting to the
  // first one. An unknown/missing value falls back to 'scan'.
  const rawTab = searchParams.get('tab')
  const tab: TabKey = isTabKey(rawTab)
    ? rawTab
    : rawTab && LEGACY_TABS[rawTab]
      ? LEGACY_TABS[rawTab]
      : 'workspace'
  const selectTab = useCallback((key: TabKey) => {
    setSearchParams({ tab: key }, { replace: false })
  }, [setSearchParams])

  const showMessage = (msg: string) => {
    setMessage(msg)
    if (timerRef.current) clearTimeout(timerRef.current)
    timerRef.current = setTimeout(() => setMessage(''), 3000)
  }

  // Single load path for the initial fetch and the retry button — previously
  // the inline retry duplicated the catch/finally body and forgot to reset
  // loading, so a failed retry left the page in a half-state.
  const loadConfig = () => {
    setLoading(true)
    setError('')
    getConfig()
      .then(setData)
      .catch((e: unknown) => setError(e instanceof Error ? e.message : t('common.failed')))
      .finally(() => setLoading(false))
  }

  useEffect(() => {
    setThemeMode(getStoredTheme()) // eslint-disable-line react-hooks/set-state-in-effect
    loadConfig()
    return () => { if (timerRef.current) clearTimeout(timerRef.current) }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [t])

  useEffect(() => {
    let cancelled = false
    reviewNotifyCount()
      .then(n => { if (!cancelled) setReviewDot(n) })
      .catch(() => { /* no dot; the links still work */ })
    return () => { cancelled = true }
  }, [])

  if (loading) {
    return (
      <div>
        <div className="skeleton skeleton-text" style={{ width: 180, height: 26, marginBottom: 10 }} />
        <div className="skeleton skeleton-text" style={{ width: 280, height: 14, marginBottom: 28 }} />
        <div className="skeleton skeleton-text" style={{ width: '100%', height: 24, marginBottom: 12 }} />
        <div className="skeleton skeleton-text" style={{ width: '100%', height: 64, marginBottom: 8 }} />
        <div className="skeleton skeleton-text" style={{ width: '100%', height: 64, marginBottom: 8 }} />
      </div>
    )
  }

  if (error) {
    return (
      <div>
        <h1 className="visually-hidden">{t('settings.title')}</h1>
        <ErrorBanner message={error} onRetry={loadConfig} />
      </div>
    )
  }

  return (
    <PageShell
      header={
        message ? <div className="message-banner" role="status">{message}</div> : undefined
      }
    >
      {/* The nav bar above already says "设置", so a page title would be the
          same words twice. The h1 stays for screen readers and the outline. */}
      <h1 className="visually-hidden">{t('settings.title')}</h1>

      {/* Two columns instead of a nine-tab strip across the top.

          Why: nine labels in one row at a 1180px measure are 130px apart each
          and read as a menu bar, not as the page's table of contents — the eye
          has to travel the full width to find "更新" at the end, and every tab
          is the same weight as every other. A vertical rail of section names at
          the panel's left edge is the same shape as the app's own rail, so
          "where am I / where can I go" is answered the same way on both levels,
          and the section list stays readable while a long form scrolls.

          The tabs stay a real tablist (aria wiring + arrow-key roving focus),
          just turned vertical: Down/Up move, Home/End jump. At ≤900px the rail
          folds back into a horizontally scrolling row, because a 196px column
          plus a form does not fit. */}
      <div className={s.layout}>
        <div className={s.navColumn}>
          <nav className={s.nav} role="tablist" aria-orientation="vertical" aria-label={t('settings.title')}>
            {TAB_KEYS.map((key) => (
              <button
                key={key}
                role="tab"
                id={`settings-tab-${key}`}
                aria-selected={tab === key}
                aria-controls={`settings-panel-${key}`}
                tabIndex={tab === key ? 0 : -1}
                className={s.navItem}
                onClick={() => selectTab(key)}
                onKeyDown={(e) => {
                  const i = TAB_KEYS.indexOf(key)
                  if (e.key === 'ArrowDown') selectTab(TAB_KEYS[(i + 1) % TAB_KEYS.length])
                  else if (e.key === 'ArrowUp') selectTab(TAB_KEYS[(i - 1 + TAB_KEYS.length) % TAB_KEYS.length])
                  else if (e.key === 'Home') selectTab(TAB_KEYS[0])
                  else if (e.key === 'End') selectTab(TAB_KEYS[TAB_KEYS.length - 1])
                  else return
                  e.preventDefault()
                }}
              >
                {t(`settings.tabs.${key}`)}
              </button>
            ))}
          </nav>

          {/* Code Review is a report reader, not a settings form: it lives as
              a link inside the Automated review section (ADR-0090) instead of
              dangling below the section list. */}
        </div>

        {/* Only the active panel is mounted; the wrapper carries the a11y wiring
            for the tablist on the left. The one line above the panel says what
            the open section is for — the nav label names it, this explains it,
            and the two are adjacent so the pairing is unambiguous. */}
        <div className={s.panel} role="tabpanel" id={`settings-panel-${tab}`} aria-labelledby={`settings-tab-${tab}`}>
          {/* The section's own heading, for the document outline only.

              Visually the left nav IS the section title — printing it again in
              the panel is the duplication this page just removed. But without
              it the outline jumps h1 ("设置") straight to the h3 block titles
              inside the cards, and a screen-reader user navigating by heading
              would never hear which section they are in. So the heading is
              kept and hidden. */}
          <h2 className="visually-hidden">{t(`settings.tabs.${tab}`)}</h2>

          <p className="section-head-desc">
            {t(`settings.tabDesc.${tab}`, { defaultValue: t('settings.subtitle') })}
          </p>
          {tab === 'workspace' && data && (
            <>
              <h3 className={s.subTitle}>{t('settings.tabs.scan')}</h3>
              <ScanRootsTab data={data} onChange={setData} showMessage={showMessage} />
              <h3 className={s.subTitle}>{t('settings.tabs.standards')}</h3>
              <StandardsTab
                key="standards"
                initialStandard={data.config.daily_code_standard || '500'}
                initialDepth={data.config.scan_depth || '2'}
                showMessage={showMessage}
              />
              <h3 className={s.subTitle}>{t('settings.tabs.authors')}</h3>
              <AuthorsTab
                key="authors"
                initialAuthor={data.config.git_author || ''}
                showMessage={showMessage}
              />
            </>
          )}
          {tab === 'appearance' && (
            <AppearanceTab themeMode={themeMode} onThemeChange={setThemeMode} showMessage={showMessage} />
          )}
          {tab === 'memory' && data && (
            <PluginsTab key="plugins" initialAutoImport={data.config.auto_import !== '0'} initialClaudeCapture={data.config.claude_session_capture === '1'} initialTargets={{ openclaw_project: data.config.openclaw_project || '', hermes_project: data.config.hermes_project || '', codebuddy_project: data.config.codebuddy_project || '' }} initialConfig={data.config} showMessage={showMessage} />
          )}
          {tab === 'skills' && (
            <SkillsTab showMessage={showMessage} />
          )}
          {tab === 'model' && data && (
            <AiTab config={data.config} showMessage={showMessage} onSaved={loadConfig} />
          )}
          {tab === 'review' && (
            <>
              <ReviewTab showMessage={showMessage} />
              <h3 className={s.subTitle}>{t('nav.codeReview')}</h3>
              <p className="section-head-desc">{t('settings.codeReviewDesc')}</p>
              <Link to="/code-review" className={s.sectionLink}>
                <Icon name="shield" size={14} />
                <span>{t('settings.codeReviewOpen')}</span>
                {reviewDot > 0 && (
                  <span className={s.navDot} title={t('nav.reviewNeedsAttention', { count: reviewDot })} />
                )}
              </Link>
            </>
          )}
          {tab === 'actions' && data && <ActionsTab initialConfig={data.config} showMessage={showMessage} />}
          {tab === 'updates' && data && (
            <UpdatesTab initialConfig={data.config} showMessage={showMessage} />
          )}
        </div>
      </div>
    </PageShell>
  )
}

export default Settings
