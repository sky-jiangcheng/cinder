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
import { render, screen, act } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import i18n from '../i18n'
import { setRailCollapsed } from '../hooks/railLayout'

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
  // The fold state is a module store (shared with the top bar's panel switch),
  // not per-mount state — reset it explicitly between cases.
  setRailCollapsed(false)
})

describe('SideRail', () => {
  it('shows the four workspace entries and a direct Settings link at the foot', () => {
    renderRail()
    expect(screen.getByText('工作区')).toBeTruthy()
    expect(screen.queryByText('审查')).toBeNull()
    expect(screen.queryByText('系统')).toBeNull()
    for (const label of ['首页', '收件箱', '仪表盘', '知识库']) {
      expect(screen.getByText(label)).toBeTruthy()
    }
    expect(screen.getByRole('link', { name: '设置' }).getAttribute('href')).toBe('/settings')
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('marks the Settings link active on /settings', () => {
    renderRail('/settings')
    expect(screen.getByRole('link', { name: '设置' }).getAttribute('aria-current')).toBe('page')
  })

  it('marks the entry the route belongs to', () => {
    renderRail('/dashboard')
    expect(screen.getByRole('link', { name: '仪表盘' }).getAttribute('aria-current')).toBe('page')
  })

  it('folds to icons, moving the names into the accessible name', () => {
    // The panel switch lives in the top bar now; here we drive the shared
    // store and assert the rail's folded rendering.
    setRailCollapsed(true)
    renderRail()

    const nav = screen.getByRole('navigation')
    expect(nav.hasAttribute('data-collapsed')).toBe(true)
    // Folded, the visible label is hidden by CSS (jsdom does not apply it), so
    // the name has to come from the link itself or the item would be unnamed.
    expect(screen.getByRole('link', { name: '仪表盘' }).getAttribute('aria-label')).toBe('仪表盘')
    expect(localStorage.getItem('repotory:rail-collapsed')).toBe('1')
  })

  it('starts folded when the machine left it folded', () => {
    setRailCollapsed(true)
    renderRail()
    expect(screen.getByRole('navigation').hasAttribute('data-collapsed')).toBe(true)
  })

  it('unfolds again and forgets nothing else', () => {
    setRailCollapsed(true)
    renderRail()
    // Toggling the shared store must re-render subscribers.
    act(() => setRailCollapsed(false))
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
interface NodePath { resolve(...p: string[]): string; join(...p: string[]): string }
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
  // BrandMark pins 16px = glyph-only knot (too faint folded, user report),
  // anything above = solid seal. Pin the wiring: folded uses a 20px seal —
  // present as a brand anchor, a step under the unfolded 22px.
  it('uses a 20px solid seal folded, 22px unfolded', async () => {
    const fs = (await import(/* @vite-ignore */ fsName)) as unknown as NodeFs
    const path = (await import(/* @vite-ignore */ pathName)) as unknown as NodePath
    const proc = (await import(/* @vite-ignore */ procName)) as unknown as NodeProcess
    const src = fs.readFileSync(path.resolve(proc.cwd(), 'src/components/SideRail.tsx'), 'utf8')
    expect(src).toMatch(/size=\{collapsed \? 20 : 22\}/)
  })
})

describe('folded rail chrome', () => {
  // CSS invariants jsdom cannot compute, pinned against the source.
  it('starts the right divider at the top bar rule, clear of the buttons', async () => {
    const css = await readCss()
    // No border-right from y=0 (it cut through the green traffic light folded);
    // the divider is a pseudo-element beginning at the top bar's bottom rule.
    expect(css).not.toMatch(/^\.rail \{[^}]*border-right:/m)
    const divider = css.slice(css.indexOf('.rail::after'))
    expect(divider.slice(0, divider.indexOf('}'))).toMatch(/top: var\(--topbar-height\)/)
  })

  it('draws the horizontal rule ONCE on the shell — one line, no stitching', async () => {
    const fs = (await import(/* @vite-ignore */ fsName)) as unknown as NodeFs
    const path = (await import(/* @vite-ignore */ pathName)) as unknown as NodePath
    const proc = (await import(/* @vite-ignore */ procName)) as unknown as NodeProcess
    const dir = path.resolve(proc.cwd(), 'src')
    const app = fs.readFileSync(path.join(dir, 'App.module.css'), 'utf8')
    const appTsx = fs.readFileSync(path.join(dir, 'App.tsx'), 'utf8')
    const topbar = fs.readFileSync(path.join(dir, 'components/TopBar.module.css'), 'utf8')
    const rail = await readCss()
    // App must actually publish the collapsed state the CSS variable keys off.
    expect(appTsx).toMatch(/data-inspector-collapsed=\{contextCollapsed \|\| undefined\}/)
    // T-shape: the BAR (horizontal) is a single element on .shell spanning
    // left rail + centre, stopping at the inspector's left edge — NOT right:0,
    // which sliced through the right rail's collapse handle. The rail and top
    // bar must NOT each draw half of it.
    const shellRule = app.slice(app.indexOf('.shell::before'))
    const shellBlock = shellRule.slice(0, shellRule.indexOf('}'))
    expect(shellBlock).toMatch(/top: var\(--topbar-height\)/)
    expect(shellBlock).toMatch(/left: 0/)
    expect(shellBlock).toMatch(/right: var\(--inspector-now\)/)
    // The inspector width tracks its collapsed state (and overlay breakpoint).
    expect(app).toMatch(/\.shell\[data-inspector-collapsed\] \{\s*--inspector-now: var\(--inspector-collapsed-width\)/)
    expect(app).toMatch(/@media \(max-width: 1024px\)["\s\S]*?--inspector-now: var\(--inspector-collapsed-width\)/)
    // rail has only the STEM (::after); no ::before horizontal half.
    expect(rail).not.toMatch(/\.rail::before \{/)
    // top bar has no border-bottom half.
    const barBlock = topbar.slice(topbar.indexOf('.bar {'), topbar.indexOf('\n}', topbar.indexOf('.bar {')))
    expect(barBlock).not.toMatch(/border-bottom:/)
  })

  it('drops the brand mark below the rule with breathing room', async () => {
    const css = await readCss()
    // padding-top = --topbar-height (48) + 8 puts the mark's top 8px below the
    // rule — measured in a real DOM. Derived off --topbar-height, NOT
    // --window-controls-inset, which resolved unreliably in the Wails webview
    // and left the mark straddling the line.
    const rail = css.slice(css.indexOf('.rail {'))
    const railBlock = rail.slice(0, rail.indexOf('}'))
    expect(railBlock).toMatch(/padding: calc\(var\(--topbar-height\) \+ 8px\)/)
    expect(railBlock).not.toMatch(/padding: calc\(28px \+ var\(--window-controls-inset/)
  })

  it('drops the folded group divider bars', async () => {
    const css = await readCss()
    // The folded rail used a border-top between group clusters — extra
    // horizontal bars that read as noise. Groups separate by whitespace now.
    const block = css.slice(css.indexOf('.rail[data-collapsed] .group + .group'))
    const rule = block.slice(0, block.indexOf('}'))
    // Match the declaration form; the comment mentions "border-top" in prose.
    expect(rule).not.toMatch(/border-top:/)
    expect(rule).toMatch(/margin-top: 16px/)
  })

  it('splits the rail colour at the rule: top bar colour above, side colour below', async () => {
    const css = await readCss()
    // Above the rule the rail must be --bg-primary like the top bar, or the
    // native-button row gets a vertical seam. Below the rule it is its own
    // --bg-secondary; the T's stem (::after) is that boundary. The switch is a
    // hard stop exactly at --topbar-height, hidden under the shell's line.
    const rail = css.slice(css.indexOf('.rail {'))
    const railBlock = rail.slice(0, rail.indexOf('}'))
    expect(railBlock).toMatch(/background: linear-gradient/)
    expect(railBlock).toMatch(/var\(--bg-primary\) 0/)
    expect(railBlock).toMatch(/var\(--bg-primary\) var\(--topbar-height\)/)
    expect(railBlock).toMatch(/var\(--bg-secondary\) var\(--topbar-height\)/)
  })

  it('renders the folded tooltip as a floating chip with a pointer and shadow', async () => {
    const css = await readCss()
    const tip = css.slice(css.indexOf('.rail[data-collapsed] .item::after'))
    expect(tip).toMatch(/box-shadow: var\(--shadow-md\)/)
    expect(css).toMatch(/\.rail\[data-collapsed\] \.item::before \{[\s\S]*?clip-path: polygon/)
  })
})
