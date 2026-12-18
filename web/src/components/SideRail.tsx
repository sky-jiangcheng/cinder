// components/SideRail.tsx — the left rail of the desktop shell.
//
// The shell is left / centre / right: this rail owns navigation, the window
// controls' corner (on macOS the title bar is hidden and the traffic lights
// land on top of the rail's top band) and the two app-wide switches.
//
// It is a grouped text nav at 216px, and folds to a 52px icon rail. The old
// navbar spent its width on seven text labels plus a wordmark; the icon rail
// that replaced it then pushed every label into a tooltip, which made the
// common case (recognising a section by name) cost a hover. Both widths ship:
// the labels are the default, and the fold is remembered per machine.
//
// The seven entries are the whole top level (ADR-0038 decision 1): Home is the
// console that both asks and searches, Knowledge holds notes and pages, and
// the dashboard owns every number. The search page and the wiki list are not
// entries any more — they are a mode and a view inside those two.

import { useEffect, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import Icon from './Icon'
import BrandMark from './BrandMark'
import { NAV_ENTRIES, NAV_GROUPS } from './navEntries'
import { getUpdateState, subscribeUpdateState } from '../api/updateStatus'
import { reviewNotifyCount } from '../api/client'
import { isDigestUnread, loadDigest, onDigestChange, readDigestConfig } from '../api/digest'
import { getCurrentLanguage, setLanguage } from '../i18n'
import s from './SideRail.module.css'

const RAIL_KEY = 'repotory:rail-collapsed'

function readCollapsed(): boolean {
  try {
    return localStorage.getItem(RAIL_KEY) === '1'
  } catch {
    return false
  }
}

export default function SideRail() {
  const { t } = useTranslation()
  const { pathname } = useLocation()
  const [collapsed, setCollapsed] = useState(readCollapsed)
  const [langOpen, setLangOpen] = useState(false)
  const langRef = useRef<HTMLDivElement>(null)
  const currentLang = getCurrentLanguage()

  const toggleCollapsed = () => {
    setCollapsed(prev => {
      const next = !prev
      try {
        localStorage.setItem(RAIL_KEY, next ? '1' : '0')
      } catch {
        // A rail that forgets its state is not worth an error.
      }
      return next
    })
  }

  // A newer release exists -> a dot on the Settings icon. The dot is a
  // pointer, not a nag: the Settings → Updates tab carries the detail.
  const [updateState, setUpdateState] = useState(getUpdateState())

  useEffect(() => subscribeUpdateState(setUpdateState), [])

  // Unread review findings -> the same dot on the Code Review icon. The
  // threshold is the user's own setting and is applied by the backend; this
  // side only decides whether to draw it. Zero means "do not disturb", and a
  // failed call means the same — navigation must not depend on it.
  const [reviewDot, setReviewDot] = useState(0)

  useEffect(() => {
    let cancelled = false
    reviewNotifyCount()
      .then(n => { if (!cancelled) setReviewDot(n) })
      .catch(() => { /* no dot; the page still works */ })
    return () => { cancelled = true }
  }, [pathname])

  // The weekly digest is an opt-in, local-only summary. Navigation must stay
  // usable if any of its three feeds fails, so every error means "no dot".
  const [digestDot, setDigestDot] = useState(false)

  useEffect(() => {
    let cancelled = false
    const refresh = () => {
      const cfg = readDigestConfig()
      if (!cfg.enabled) {
        setDigestDot(false)
        return
      }
      loadDigest()
        .then(d => { if (!cancelled) setDigestDot(isDigestUnread(cfg, d)) })
        .catch(() => { if (!cancelled) setDigestDot(false) })
    }
    refresh()
    const off = onDigestChange(refresh)
    return () => { cancelled = true; off() }
  }, [pathname])

  useEffect(() => {
    if (!langOpen) return
    const handler = (e: MouseEvent) => {
      if (langRef.current && !langRef.current.contains(e.target as Node)) setLangOpen(false)
    }
    document.addEventListener('mousedown', handler)
    return () => document.removeEventListener('mousedown', handler)
  }, [langOpen])

  return (
    <nav className={s.rail} data-collapsed={collapsed || undefined} aria-label={t('nav.main')}>
      {/* The brand mark doubles as the rail's top edge. The window's drag
          surface is the strip above the centre column, so the corner that
          holds the native window buttons stays free of webview handles. */}
      <Link to="/" className={s.brand} aria-label={t('nav.home')}>
        {/* Folded, the rail is a calm icon track. A 22px solid ink seal sits
            heavy right under the native window buttons and reads as a block
            next to the line icons. At 16px BrandMark draws the knot alone
            (its glyph-only regime) — same shape language as the nav icons, a
            quiet brand anchor instead of a slab. Unfolded, keep the full seal. */}
        <BrandMark size={collapsed ? 16 : 22} className={s.brandMark} />
        <span className={s.brandName}>Cinder</span>
      </Link>

      <div className={s.groups}>
        {NAV_GROUPS.map(group => (
          <div className={s.group} key={group.key}>
            <div className={s.groupLabel}>{t(group.labelKey)}</div>
            {NAV_ENTRIES.filter(e => e.group === group.key).map(entry => {
              const label = t(entry.labelKey)
              const isActive = entry.active(pathname)
              return (
                <Link
                  key={entry.to}
                  to={entry.to}
                  className={`${s.item} ${isActive ? s.itemActive : ''}`}
                  // Folded, the label is not rendered, so the accessible name
                  // has to come from here; unfolded it would only duplicate
                  // the visible text.
                  aria-label={collapsed ? label : undefined}
                  aria-current={isActive ? 'page' : undefined}
                  data-tip={label}
                >
                  <Icon name={entry.icon} size={16} />
                  <span className={s.itemLabel}>{label}</span>
                  {entry.to === '/settings' && updateState.phase === 'available' && (
                    <span
                      className={s.updateDot}
                      title={t('nav.updateAvailable', { version: updateState.info?.latest ?? '' })}
                    />
                  )}
                  {entry.to === '/code-review' && reviewDot > 0 && (
                    <span className={s.updateDot} title={t('nav.reviewNeedsAttention', { count: reviewDot })} />
                  )}
                  {entry.to === '/inbox' && digestDot && (
                    <span className={s.updateDot} title={t('nav.digestUnread')} />
                  )}
                </Link>
              )
            })}
          </div>
        ))}
      </div>

      <div className={s.railFoot}>
        <div className={s.switcher} ref={langRef}>
          <button
            type="button"
            className={s.item}
            onClick={() => setLangOpen(v => !v)}
            aria-label={collapsed ? t('nav.language') : undefined}
            aria-expanded={langOpen}
            data-tip={t('nav.language')}
          >
            <Icon name="globe" size={16} />
            <span className={s.itemLabel}>{t('nav.language')}</span>
          </button>
          {langOpen && (
            <div className={s.menu} role="menu">
              <button
                type="button"
                role="menuitemradio"
                aria-checked={currentLang === 'zh-CN'}
                className={`${s.menuItem} ${currentLang === 'zh-CN' ? s.menuItemActive : ''}`}
                onClick={() => { setLanguage('zh-CN'); setLangOpen(false) }}
              >
                <span>中文</span>
              </button>
              <button
                type="button"
                role="menuitemradio"
                aria-checked={currentLang === 'en'}
                className={`${s.menuItem} ${currentLang === 'en' ? s.menuItemActive : ''}`}
                onClick={() => { setLanguage('en'); setLangOpen(false) }}
              >
                <span>English</span>
              </button>
            </div>
          )}
        </div>

        <button
          type="button"
          className={s.item}
          onClick={toggleCollapsed}
          aria-label={collapsed ? t('nav.railExpand') : undefined}
          data-tip={collapsed ? t('nav.railExpand') : t('nav.railCollapse')}
        >
          <Icon name="panel-left" size={16} />
          <span className={s.itemLabel}>{t('nav.railCollapse')}</span>
        </button>
      </div>
    </nav>
  )
}
