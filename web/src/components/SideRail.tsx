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
// Four primary entries (ADR-0088, 补注 ADR-0089): Settings / Review / Code
// Review are no longer top-level rows or a bottom-of-rail popover — the rail
// has one direct Settings link at its foot, and Review + Code Review live
// inside the Settings page's left nav. The search page and the wiki list are
// a mode and a view inside Knowledge and Home, not entries.

import { useEffect, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import Icon from './Icon'
import BrandMark from './BrandMark'
import { NAV_ENTRIES, NAV_GROUPS } from './navEntries'
import { getUpdateState, subscribeUpdateState } from '../api/updateStatus'
import { reviewNotifyCount } from '../api/client'
import { isDigestUnread, loadDigest, onDigestChange, readDigestConfig } from '../api/digest'
import { useRailCollapsed } from '../hooks/railLayout'
import s from './SideRail.module.css'

export default function SideRail() {
  const { t } = useTranslation()
  const { pathname } = useLocation()
  // Fold state is shared with the window bar's panel switch via the store.
  const collapsed = useRailCollapsed()

  // A newer release exists -> a dot on the Settings link. The dot is a
  // pointer, not a nag: the Settings → Updates tab carries the detail.
  const [updateState, setUpdateState] = useState(getUpdateState())

  useEffect(() => subscribeUpdateState(setUpdateState), [])

  // Unread review findings -> the same dot on the Settings link, since Review
  // and Code Review now live inside Settings (ADR-0089). The threshold is the
  // user's own setting and is applied by the backend; this side only decides
  // whether to draw it. Zero means "do not disturb".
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

  const settingsDot =
    updateState.phase === 'available'
      ? t('nav.updateAvailable', { version: updateState.info?.latest ?? '' })
      : reviewDot > 0
        ? t('nav.reviewNeedsAttention', { count: reviewDot })
        : ''

  const settingsLabel = t('nav.settings')

  return (
    <nav className={s.rail} data-collapsed={collapsed || undefined} aria-label={t('nav.main')}>
      {/* The brand mark doubles as the rail's top edge. The window's drag
          surface is the strip above the centre column, so the corner that
          holds the native window buttons stays free of webview handles. */}
      <Link to="/" className={s.brand} aria-label={t('nav.home')}>
        {/* The mark stays a solid seal in both widths — it is the brand
            anchor. At 16px BrandMark drops the field and draws only the knot,
            which read too faint folded (user report); a step smaller than the
            unfolded seal keeps it present without being a slab. */}
        <BrandMark size={collapsed ? 20 : 22} className={s.brandMark} />
        <span className={s.brandName}>Cinder</span>
      </Link>

      <div className={s.groups}>
        {NAV_GROUPS.map(group => {
          const entries = NAV_ENTRIES.filter(e => e.group === group.key)
          if (entries.length === 0) return null
          return (
            <div className={s.group} key={group.key}>
              <div className={s.groupLabel}>{t(group.labelKey)}</div>
              {entries.map(entry => {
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
                    {entry.to === '/inbox' && digestDot && (
                      <span className={s.updateDot} title={t('nav.digestUnread')} />
                    )}
                  </Link>
                )
              })}
            </div>
          )
        })}
      </div>

      <div className={s.railFoot}>
        <Link
          to="/settings"
          className={`${s.item} ${pathname.startsWith('/settings') ? s.itemActive : ''}`}
          aria-label={collapsed ? settingsLabel : undefined}
          aria-current={pathname.startsWith('/settings') ? 'page' : undefined}
          data-tip={settingsLabel}
        >
          <Icon name="settings" size={16} />
          <span className={s.itemLabel}>{settingsLabel}</span>
          {settingsDot && <span className={s.updateDot} title={settingsDot} />}
        </Link>
      </div>
    </nav>
  )
}
