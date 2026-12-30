// @vitest-environment jsdom
// TopBar.test.tsx — the bar above the centre column.
//
// What this pins: the bar names the section the route belongs to, ⌘K is
// reachable from the bar (not only from the keyboard), and the rail's switch
// exists here only while the rail is open — when it is folded, the handle on
// the window's right edge is the way back and the bar draws nothing, so the
// same panel icon never appears twice on one line.

import { describe, expect, it, vi, beforeAll, beforeEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import i18n from '../i18n'

import TopBar from './TopBar'
import { setRailCollapsed } from '../hooks/railLayout'

const renderBar = (pathname: string, inspectorCollapsed = true, inspectorVisible = true, windowControls = false) => {
  const onOpenPalette = vi.fn()
  const onToggleInspector = vi.fn()
  render(
    <MemoryRouter initialEntries={[pathname]}>
      <TopBar
        onOpenPalette={onOpenPalette}
        inspectorCollapsed={inspectorCollapsed}
        inspectorVisible={inspectorVisible}
        onToggleInspector={onToggleInspector}
        windowControls={windowControls}
      />
    </MemoryRouter>,
  )
  return { onOpenPalette, onToggleInspector }
}

beforeAll(async () => {
  await i18n.changeLanguage('zh-CN')
})

beforeEach(() => {
  // The panel switch reads the shared fold store; reset it between cases.
  setRailCollapsed(false)
})

describe('TopBar', () => {
  it('names the group and the section of the current route', () => {
    renderBar('/dashboard')
    expect(screen.getByText('工作区')).toBeTruthy()
    expect(screen.getByText('仪表盘')).toBeTruthy()
  })

  it('follows a detail route back to the entry that owns it', () => {
    // /project/7 has no entry of its own — it belongs to the dashboard.
    renderBar('/project/7')
    expect(screen.getByText('仪表盘')).toBeTruthy()
  })

  it('opens the command palette from the bar', () => {
    const { onOpenPalette } = renderBar('/')
    // The entry is a shortcut chip now, not a text field: its visible text is
    // "⌘K" and the label carries the words, so the control is found by role.
    fireEvent.click(screen.getByRole('button', { name: '搜索或提问…' }))
    expect(onOpenPalette).toHaveBeenCalledTimes(1)
  })

  it('draws no rail switch while the rail is folded', () => {
    // The folded rail is a 28px handle on the window's right edge, and its
    // own icon sits on this row's line. A second icon here was that handle's
    // twin 30px to the left — one state, two identical buttons.
    renderBar('/', true)
    expect(screen.queryByRole('button', { name: '展开上下文栏' })).toBeNull()
    expect(screen.queryByRole('button', { name: '收起上下文栏' })).toBeNull()
  })

  it('offers the switch while the rail is open', () => {
    const { onToggleInspector } = renderBar('/', false)
    const btn = screen.getByRole('button', { name: '收起上下文栏' })
    expect(btn.getAttribute('aria-pressed')).toBe('true')
    fireEvent.click(btn)
    expect(onToggleInspector).toHaveBeenCalledTimes(1)
  })

  it('draws no rail switch when the rail is hidden by preference', () => {
    // The settings preference hides the whole column; the bar must not keep a
    // second toggle that would point at a rail that does not exist.
    renderBar('/', false, false)
    expect(screen.queryByRole('button', { name: '展开上下文栏' })).toBeNull()
    expect(screen.queryByRole('button', { name: '收起上下文栏' })).toBeNull()
  })

  it('carries the panel switch and back/forward tools on one row', () => {
    renderBar('/')
    // The left rail's fold switch moved here from the rail's own footer.
    expect(screen.getByRole('button', { name: '收起导航栏' })).toBeTruthy()
    expect(screen.getByRole('button', { name: '后退' })).toBeTruthy()
    expect(screen.getByRole('button', { name: '前进' })).toBeTruthy()
  })

  it('marks the bar to inset past the native window buttons on macOS', () => {
    render(
      <MemoryRouter>
        <TopBar
          onOpenPalette={() => {}}
          inspectorCollapsed
          inspectorVisible
          onToggleInspector={() => {}}
          windowControls
        />
      </MemoryRouter>,
    )
    // A <header> is exposed as the banner landmark; the data attribute lets
    // CSS inset the tools past the traffic lights on macOS.
    expect(screen.getByRole('banner').hasAttribute('data-controls')).toBe(true)
  })
})
