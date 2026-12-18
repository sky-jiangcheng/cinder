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
      <SideRail />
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

// Read CSS through a runtime-assembled dynamic import so tsc needs no
// @types/node (this project does not depend on it). Same pattern as
// styles/semanticInk.test.ts.
const fsName = 'node:' + 'fs'
const pathName = 'node:' + 'path'
const procName = 'node:' + 'process'
interface NodeFs { readFileSync(p: string, enc: string): string }
interface NodePath { resolve(...p: string[]): string }
interface NodeProcess { cwd(): string }

async function readCss(): Promise<string> {
  const fs = (await import(/* @vite-ignore */ fsName)) as unknown as NodeFs
  const path = (await import(/* @vite-ignore */ pathName)) as unknown as NodePath
  const proc = (await import(/* @vite-ignore */ procName)) as unknown as NodeProcess
  return fs.readFileSync(path.resolve(proc.cwd(), 'src/components/SideRail.module.css'), 'utf8')
}

describe('folded rail scroll containers', () => {
  // jsdom does not resolve the CSS cascade for computed overflow, so this
  // invariant is pinned against the stylesheet text. With overflow-y:auto the
  // browser computes overflow-x:auto too, and the folded tooltip's ::after
  // widened the scroll area into a stray horizontal bar; clip/hidden is not an
  // option (it cuts the tooltip). The fix drops the scroll container in the
  // folded state entirely.
  it('drops the .groups scroller when folded instead of clipping the tooltip', async () => {
    const css = await readCss()
    expect(css).toMatch(/\.rail\[data-collapsed\] \.groups \{[\s\S]*?overflow: visible/)
  })
})

describe('folded brand mark', () => {
  // BrandMark already pins 16px = glyph-only knot, 22px = solid seal. Pin the
  // wiring here: folded drops to 16 so the rail is a calm icon track, not a
  // heavy block under the native window buttons.
  it('switches the mark to the 16px glyph when collapsed', async () => {
    const fs = (await import(/* @vite-ignore */ fsName)) as unknown as NodeFs
    const path = (await import(/* @vite-ignore */ pathName)) as unknown as NodePath
    const proc = (await import(/* @vite-ignore */ procName)) as unknown as NodeProcess
    const src = fs.readFileSync(path.resolve(proc.cwd(), 'src/components/SideRail.tsx'), 'utf8')
    expect(src).toMatch(/size=\{collapsed \? 16 : 22\}/)
  })
})
