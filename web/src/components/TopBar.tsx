// components/TopBar.tsx — the 48px bar above the centre column.
//
// It carries three things and nothing else: where you are (the page's name),
// the way out of the page (⌘K), and — only while the context rail is open —
// the switch that folds it. The bar is the window's drag surface on macOS, so
// every control inside it opts out of dragging.
//
// The switch is deliberately absent when the rail is folded: the rail's own
// handle on the window's right edge is the way back, and it sits on the same
// line as this row, so drawing both put two identical panel icons 30px apart
// — the same button printed twice. The slot stays occupied (an empty span) so
// the ⌘K chip does not slide when the rail is folded or unfolded.
//
// One word, not a trail. The old bar printed "工作区 / 仪表盘": the group is
// already lit in the rail, and the page name is already the page. A trail also
// had nowhere to put a record's title, so detail routes read "工作区 /
// 仪表盘" while the record's own name sat below it — two headings, one of them
// useless. The bar names the section once; the page names the record.

import { useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import Icon from './Icon'
import { NAV_GROUPS, entryForPath } from './navEntries'
import { toggleRailCollapsed, useRailCollapsed } from '../hooks/railLayout'
import { stripDoubleClick, stripMouseDown } from '../utils/windowTitlebar'
import s from './TopBar.module.css'

interface Props {
  onOpenPalette: () => void
  /** True when the inspector is folded to its handle. */
  inspectorCollapsed: boolean
  /** False when the inspector rail is hidden by the settings preference. */
  inspectorVisible: boolean
  onToggleInspector: () => void
  /** macOS hides the native title bar; the traffic lights sit over the bar's
      left corner, so the tool row must start after them. */
  windowControls?: boolean
}

export default function TopBar({ onOpenPalette, inspectorCollapsed, inspectorVisible, onToggleInspector, windowControls = false }: Props) {
  const { t } = useTranslation()
  const { pathname } = useLocation()
  const navigate = useNavigate()
  const railCollapsed = useRailCollapsed()
  const entry = entryForPath(pathname)
  const title = t(entry.titleKey ?? entry.labelKey)
  const group = NAV_GROUPS.find(g => g.key === entry.group)
  const toggleLabel = t('shell.contextHide')

  return (
    <header
      className={s.bar}
      data-controls={windowControls || undefined}
      onMouseDown={stripMouseDown}
      onDoubleClick={stripDoubleClick}
    >
      {/* The compact tool row (qoder-style): the native traffic lights are
          painted at fixed window coordinates on the left, so the tools start
          after a left inset that keeps clear of them. Everything here shares
          one baseline with the title. Strips stay draggable; buttons opt out. */}
      <div className={s.tools}>
        <button
          type="button"
          className={s.toolBtn}
          onClick={toggleRailCollapsed}
          aria-label={t(railCollapsed ? 'nav.railExpand' : 'nav.railCollapse')}
          title={t(railCollapsed ? 'nav.railExpand' : 'nav.railCollapse')}
        >
          <Icon name="panel-left" size={16} />
        </button>
        <span className={s.toolSep} aria-hidden="true" />
        <button
          type="button"
          className={s.toolBtn}
          onClick={() => navigate(-1)}
          aria-label={t('nav.goBack')}
          title={t('nav.goBack')}
        >
          <Icon name="arrow-up" size={16} className={s.arrowLeft} />
        </button>
        <button
          type="button"
          className={s.toolBtn}
          onClick={() => navigate(1)}
          aria-label={t('nav.goForward')}
          title={t('nav.goForward')}
        >
          <Icon name="arrow-up" size={16} className={s.arrowRight} />
        </button>
      </div>

      <div className={s.title} title={title}>
        <span>{title}</span>
        {group ? <span className={s.titleBadge}>{t(group.labelKey)}</span> : null}
      </div>

      {/* A chip, not a field. Drawn as a 260px输入框 it sat right next to the
          page's own search box on Knowledge and Dashboard and read as the same
          control twice — except one filters the list and the other opens the
          command palette. The chip says "shortcut", so the two stop competing. */}
      <button
        type="button"
        className={s.search}
        onClick={onOpenPalette}
        aria-label={t('nav.searchPlaceholder')}
        title={`${t('nav.searchPlaceholder')} (⌘K)`}
      >
        <Icon name="search" size={14} />
        <kbd className={s.kbd}>⌘K</kbd>
      </button>

      {!inspectorVisible || inspectorCollapsed ? (
        <span className={s.iconSlot} aria-hidden="true" />
      ) : (
        <button
          type="button"
          className={s.iconBtn}
          onClick={onToggleInspector}
          aria-pressed="true"
          aria-label={toggleLabel}
          title={toggleLabel}
        >
          <Icon name="panel-right" size={15} />
        </button>
      )}
    </header>
  )
}
