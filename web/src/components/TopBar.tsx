// components/TopBar.tsx — the 40px bar above the centre column.
//
// It carries three things and nothing else: where you are (the section's
// group and name), the way out of the page (⌘K), and the inspector's switch.
// The bar is the window's drag surface on macOS, so every control inside it
// opts out of dragging.
//
// The breadcrumb names the section, not the record. A second crumb would need
// the record's title, which lives in the page's own header — repeating it here
// would be the same words twice on every detail route.

import { useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import Icon from './Icon'
import { NAV_GROUPS, entryForPath } from './navEntries'
import { stripDoubleClick, stripMouseDown } from '../utils/windowTitlebar'
import s from './TopBar.module.css'

interface Props {
  onOpenPalette: () => void
  /** True when the inspector is folded to its handle. */
  inspectorCollapsed: boolean
  onToggleInspector: () => void
}

export default function TopBar({ onOpenPalette, inspectorCollapsed, onToggleInspector }: Props) {
  const { t } = useTranslation()
  const { pathname } = useLocation()
  const entry = entryForPath(pathname)
  const group = NAV_GROUPS.find(g => g.key === entry.group)
  const toggleLabel = inspectorCollapsed ? t('shell.contextShow') : t('shell.contextHide')

  return (
    <header
      className={s.bar}
      onMouseDown={stripMouseDown}
      onDoubleClick={stripDoubleClick}
    >
      <nav className={s.crumbs} aria-label={t('shell.breadcrumb')}>
        <span className={s.crumbGroup}>{group ? t(group.labelKey) : ''}</span>
        <span className={s.crumbSep} aria-hidden="true">/</span>
        <span className={s.crumb}>{t(entry.labelKey)}</span>
      </nav>

      <button type="button" className={s.search} onClick={onOpenPalette}>
        <Icon name="search" size={14} />
        <span className={s.searchText}>{t('nav.searchPlaceholder')}</span>
        <kbd className={s.kbd}>⌘K</kbd>
      </button>

      <button
        type="button"
        className={s.iconBtn}
        onClick={onToggleInspector}
        aria-pressed={!inspectorCollapsed}
        aria-label={toggleLabel}
        title={toggleLabel}
      >
        <Icon name="panel-right" size={15} />
      </button>
    </header>
  )
}
