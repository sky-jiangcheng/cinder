// @vitest-environment jsdom
// SideRail.test.tsx — the left rail's two widths.
//
// What this pins:
//   - the rail is a grouped TEXT nav by default: every entry's name is on
//     screen, so the common case (recognise a section by name) costs no hover;
//   - folding is the same markup with `data-collapsed`, which hides the labels
//     and moves the names into the accessible name + tooltip;
//   - the fold is remembered per machine.

import { describe, expect, it, vi, beforeEach, beforeAll } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import i18n from '../i18n'

vi.mock('../api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/client')>()
  return { ...actual, reviewNotifyCount: vi.fn().mockResolvedValue(0) }
})

vi.mock('../api/updateStatus', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/updateStatus')>()
  return {
    ...actual,
    getUpdateState: vi.fn().mockReturnValue({ phase: 'idle' }),
    subscribeUpdateState: vi.fn().mockReturnValue(() => {}),
  }
})

vi.mock('../api/digest', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/digest')>()
  return {
    ...actual,
    readDigestConfig: vi.fn().mockReturnValue({ enabled: false }),
    loadDigest: vi.fn().mockResolvedValue(null),
    onDigestChange: vi.fn().mockReturnValue(() => {}),
  }
})

import SideRail from './SideRail'

const renderRail = (pathname = '/') =>
  render(
    <MemoryRouter initialEntries={[pathname]}>
      <SideRail themeMode="light" onThemeChange={() => {}} />
    </MemoryRouter>,
  )

beforeAll(async () => {
  await i18n.changeLanguage('zh-CN')
})

beforeEach(() => {
  localStorage.clear()
})

describe('SideRail', () => {
  it('shows every entry name and its group label unfolded', () => {
    renderRail()
    expect(screen.getByText('工作区')).toBeTruthy()
    expect(screen.getByText('审查')).toBeTruthy()
    expect(screen.getByText('系统')).toBeTruthy()
    // Seven entries, each named on screen — no tooltip needed to read them.
    for (const label of ['首页', '收件箱', '仪表盘', '知识库', '审核', '代码审查', '设置']) {
      expect(screen.getByText(label)).toBeTruthy()
    }
  })

  it('marks the entry the route belongs to', () => {
    renderRail('/dashboard')
    expect(screen.getByRole('link', { name: '仪表盘' }).getAttribute('aria-current')).toBe('page')
  })

  it('folds to icons, moving the names into the accessible name', () => {
    renderRail()
    fireEvent.click(screen.getByText('收起导航栏'))

    const nav = screen.getByRole('navigation')
    expect(nav.hasAttribute('data-collapsed')).toBe(true)
    // Folded, the visible label is hidden by CSS (jsdom does not apply it), so
    // the name has to come from the link itself or the item would be unnamed.
    expect(screen.getByRole('link', { name: '仪表盘' }).getAttribute('aria-label')).toBe('仪表盘')
    expect(localStorage.getItem('repotory:rail-collapsed')).toBe('1')
  })

  it('starts folded when the machine left it folded', () => {
    localStorage.setItem('repotory:rail-collapsed', '1')
    renderRail()
    expect(screen.getByRole('navigation').hasAttribute('data-collapsed')).toBe(true)
  })

  it('unfolds again and forgets nothing else', () => {
    localStorage.setItem('repotory:rail-collapsed', '1')
    renderRail()
    fireEvent.click(screen.getByRole('button', { name: '展开导航栏' }))
    expect(screen.getByRole('navigation').hasAttribute('data-collapsed')).toBe(false)
    expect(localStorage.getItem('repotory:rail-collapsed')).toBe('0')
    expect(screen.getByText('仪表盘')).toBeTruthy()
  })
})
