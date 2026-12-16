// @vitest-environment jsdom
// TopBar.test.tsx — the bar above the centre column.
//
// What this pins: the breadcrumb names the section the route belongs to, ⌘K
// is reachable from the bar (not only from the keyboard), and the inspector's
// switch lives here — one control for one state, with the folded handle on the
// right edge as the other way back.

import { describe, expect, it, vi, beforeAll } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import i18n from '../i18n'

import TopBar from './TopBar'

const renderBar = (pathname: string, inspectorCollapsed = true) => {
  const onOpenPalette = vi.fn()
  const onToggleInspector = vi.fn()
  render(
    <MemoryRouter initialEntries={[pathname]}>
      <TopBar
        onOpenPalette={onOpenPalette}
        inspectorCollapsed={inspectorCollapsed}
        onToggleInspector={onToggleInspector}
      />
    </MemoryRouter>,
  )
  return { onOpenPalette, onToggleInspector }
}

beforeAll(async () => {
  await i18n.changeLanguage('zh-CN')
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

  it('offers the inspector switch and says which way it will go', () => {
    const { onToggleInspector } = renderBar('/', true)
    const btn = screen.getByRole('button', { name: '展开上下文栏' })
    expect(btn.getAttribute('aria-pressed')).toBe('false')
    fireEvent.click(btn)
    expect(onToggleInspector).toHaveBeenCalledTimes(1)
  })

  it('reports the inspector as open when it is', () => {
    renderBar('/', false)
    expect(screen.getByRole('button', { name: '收起上下文栏' }).getAttribute('aria-pressed')).toBe('true')
  })
})
