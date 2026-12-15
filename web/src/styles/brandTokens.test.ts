// brandTokens.test.ts — the palette is not a copy of the brand's palette;
// the WARM palette IS the brand's palette.
//
// The regression this prevents: this brand shipped four half-landed
// rebrands, and every one of them was a hand-kept copy (CONTRIBUTING.md,
// "Brand icon domains" — "the four half-landed rebrands were all caused by
// hand-maintained copies"). The UI's palette was the newest copy: the app
// wore a neutral grey with a Tailwind blue accent, and the brand's own
// warm-paper and near-black appeared in exactly ONE component — the mark in
// the rail. Nothing failed. The mismatch just read as "this icon doesn't
// look like this product" (ADR-0037).
//
// So this file never hardcodes a brand colour. It reads build/icon.svg —
// the brand SSOT — and compares.
//
// ADR-0082 changed WHAT is compared, not HOW. The app now has two palettes
// (graphite, the default; warm, the ADR-0050 family kept whole) and two
// modes, so there are four token blocks instead of two. The brand binding
// that used to hold for "the light theme" now holds for the WARM palette,
// and the tests say so explicitly: a reader who expects the graphite
// default to wear brand ink should find the reason here rather than
// discovering it as a failing assertion.
//
// The contrast half asserts a PROPERTY (WCAG AA 4.5:1 for text and the
// accent, 3:1 for control borders) rather than a magic value, so re-tuning
// a palette does not require editing this file — and re-tuning it into a
// failure does not go unnoticed.

import { describe, it, expect } from 'vitest'

const fsName = 'node:' + 'fs'
const pathName = 'node:' + 'path'
const procName = 'node:' + 'process'

interface NodeFs {
  readFileSync(p: string, enc: string): string
  readdirSync(p: string, opts: { withFileTypes: true }): NodeDirent[]
}
interface NodeDirent {
  name: string
  isDirectory(): boolean
}
interface NodePath {
  resolve(...p: string[]): string
  join(...p: string[]): string
}
interface NodeProcess {
  cwd(): string
}

async function readRepoFile(...segments: string[]): Promise<string> {
  const fs = (await import(/* @vite-ignore */ fsName)) as unknown as NodeFs
  const path = (await import(/* @vite-ignore */ pathName)) as unknown as NodePath
  const proc = (await import(/* @vite-ignore */ procName)) as unknown as NodeProcess
  return fs.readFileSync(path.resolve(proc.cwd(), ...segments), 'utf8')
}

// --- WCAG contrast ---------------------------------------------------------

function channel(v: number): number {
  const s = v / 255
  return s <= 0.04045 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4)
}

function luminance(hex: string): number {
  const h = hex.replace('#', '')
  const r = parseInt(h.slice(0, 2), 16)
  const g = parseInt(h.slice(2, 4), 16)
  const b = parseInt(h.slice(4, 6), 16)
  return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)
}

function contrast(a: string, b: string): number {
  const la = luminance(a)
  const lb = luminance(b)
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05)
}

// --- CSS parsing -----------------------------------------------------------

/**
 * The body of the `{ ... }` block introduced by `selector`.
 *
 * The selector must start a line. `[data-theme="dark"] {` is a SUFFIX of
 * `[data-palette="warm"][data-theme="dark"] {`, so a plain indexOf would
 * resolve the first block to whichever of the two happens to come first in
 * the file — a silent, order-dependent test that passes for the wrong
 * reason. Anchoring at line start makes the two selectors distinct.
 */
function cssBlock(css: string, selector: string): string {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const at = css.search(new RegExp(`^${escaped}\\s*\\{`, 'm'))
  expect(at, `${selector} not found in tokens.css`).toBeGreaterThan(-1)
  const open = css.indexOf('{', at)
  let depth = 0
  for (let i = open; i < css.length; i++) {
    if (css[i] === '{') depth++
    else if (css[i] === '}') {
      depth--
      if (depth === 0) return css.slice(open + 1, i)
    }
  }
  throw new Error(`unterminated block for ${selector}`)
}

/** Every `--name: value` declaration in a block, lower-cased hex values. */
function cssVars(block: string): Record<string, string> {
  const vars: Record<string, string> = {}
  for (const m of block.matchAll(/(--[a-z0-9-]+)\s*:\s*([^;]+);/gi)) {
    vars[m[1]] = m[2].trim().toLowerCase()
  }
  return vars
}

// --- The brand SSOT --------------------------------------------------------

interface Master {
  /** The seal's ground: the solid warm ink field. */
  ink: string
  /** The letter knocked out of the field: the off-white paper. */
  paper: string
}

async function readMaster(): Promise<Master> {
  // The master is an inverse seal (ADR-0050): a solid ink field rect with the
  // glyph path knocked out of it in paper. There is no hairline frame to read
  // any more — the two brand colours are the field's fill and the glyph's.
  const svg = await readRepoFile('..', 'build', 'icon.svg')
  const ink = /<rect width="512" height="512" fill="(#[0-9A-Fa-f]{6})"/.exec(svg)
  const paper = /<path[^>]*\sfill="(#[0-9A-Fa-f]{6})"/.exec(svg)
  expect(ink, 'brand master: could not read the ink field').not.toBeNull()
  expect(paper, 'brand master: could not read the paper glyph').not.toBeNull()
  return { ink: ink![1].toUpperCase(), paper: paper![1].toUpperCase() }
}

// --- The tokens ------------------------------------------------------------

interface Theme {
  name: string
  vars: Record<string, string>
}

/**
 * The four palette × mode blocks. `graphite` is the default (`:root` plus
 * the dark override); `warm` is the ADR-0050 family.
 */
interface Palettes {
  graphiteLight: Theme
  graphiteDark: Theme
  warmLight: Theme
  warmDark: Theme
}

async function readPalettes(): Promise<Palettes> {
  const css = await readRepoFile('src', 'styles', 'design-system', 'tokens.css')
  return {
    graphiteLight: { name: 'graphite-light', vars: cssVars(cssBlock(css, ':root')) },
    graphiteDark: { name: 'graphite-dark', vars: cssVars(cssBlock(css, '[data-theme="dark"]')) },
    warmLight: { name: 'warm-light', vars: cssVars(cssBlock(css, '[data-palette="warm"]')) },
    warmDark: { name: 'warm-dark', vars: cssVars(cssBlock(css, '[data-palette="warm"][data-theme="dark"]')) },
  }
}

/** Surfaces that carry text in the app. */
const TEXT_SURFACES = ['--bg-primary', '--bg-secondary', '--bg-tertiary']

describe('brand palette', () => {
  it('declares the master colours once, and no palette re-declares them', async () => {
    const master = await readMaster()
    const p = await readPalettes()
    expect(p.graphiteLight.vars['--brand-paper'], '--brand-paper').toBe(master.paper.toLowerCase())
    expect(p.graphiteLight.vars['--brand-ink'], '--brand-ink').toBe(master.ink.toLowerCase())
    // The mark does not change with the theme, so there is nothing to
    // override. A second declaration is how a palette starts to drift away
    // from the icon in the dock.
    for (const theme of [p.graphiteDark, p.warmLight, p.warmDark]) {
      expect(theme.vars['--brand-paper'], `${theme.name} re-declares --brand-paper`).toBeUndefined()
      expect(theme.vars['--brand-ink'], `${theme.name} re-declares --brand-ink`).toBeUndefined()
    }
  })

  it('the warm palette wears the brand ink as its text, and the brand paper in the dark mode', async () => {
    // The warm family is the one ADR-0050 pinned, so the binding it
    // asserted still holds — for this palette. Ink on paper, paper on ink:
    // if either drifts to a third colour the warm theme stops reading as
    // the same object as the mark.
    const master = await readMaster()
    const p = await readPalettes()
    expect(p.warmLight.vars['--text-primary']).toBe(master.ink.toLowerCase())
    expect(p.warmDark.vars['--text-primary']).toBe(master.paper.toLowerCase())
  })

  it('the graphite default deliberately does NOT wear the brand colours as text', async () => {
    // ADR-0082's whole point: the neutral workbench palette is not the
    // brand palette, and the mark carries the brand instead. If a future
    // change "fixes" graphite by painting its text brand ink, this test
    // says that was a decision and not a drift.
    const master = await readMaster()
    const p = await readPalettes()
    expect(p.graphiteLight.vars['--text-primary']).not.toBe(master.ink.toLowerCase())
    expect(p.graphiteDark.vars['--text-primary']).not.toBe(master.paper.toLowerCase())
  })

  it('no palette wears the cold blue the brand used to wear', async () => {
    // The old accent was Tailwind blue-600 with a pale blue twin, chosen
    // because it was the default — not because it belonged to this brand.
    // Leaving them in is what made the app read as "a neutral-blue tool
    // with a cream sticker in the corner".
    const p = await readPalettes()
    for (const theme of [p.graphiteLight, p.graphiteDark, p.warmLight, p.warmDark]) {
      expect(theme.vars['--accent'], theme.name).not.toBe('#2563eb')
      expect(theme.vars['--accent-soft'], theme.name).not.toBe('#eff6ff')
      expect(theme.vars['--accent'], theme.name).not.toBe('#60a5fa')
      expect(theme.vars['--accent-soft'], theme.name).not.toBe('#1e3a5f')
    }
  })

  it('draws the mark from the same colours as the master', async () => {
    // The chain the ADR wants unbroken: master → tokens → component. If the
    // component is edited with a hand-picked cream, the app and the icon in
    // the dock become two products again.
    const master = await readMaster()
    const src = await readRepoFile('src', 'components', 'BrandMark.tsx')
    expect(src).toContain(master.paper)
    expect(src).toContain(master.ink)
  })
})

describe('palette contrast', () => {
  it('keeps the accent readable on every surface it lands on', async () => {
    // ADR-0037's hard gate: the accent carries text, chips, borders and the
    // primary button, and it must clear AA against all of them — in every
    // palette and both modes. Asserted as a property, so re-tuning a
    // palette does not mean editing this file.
    const p = await readPalettes()
    for (const theme of [p.graphiteLight, p.graphiteDark, p.warmLight, p.warmDark]) {
      const accent = theme.vars['--accent']
      const surfaces = [...TEXT_SURFACES, '--bg-hover', '--bg-active', '--accent-soft']
      for (const surface of surfaces) {
        const bg = theme.vars[surface]
        expect(bg, `${theme.name}: ${surface} is not defined`).toBeTruthy()
        expect(
          contrast(accent, bg),
          `${theme.name}: --accent on ${surface} is below WCAG AA 4.5:1`,
        ).toBeGreaterThanOrEqual(4.5)
      }
      // ...and as a background, with the card surface as the text on top.
      expect(
        contrast(theme.vars['--bg-secondary'], accent),
        `${theme.name}: --bg-secondary on --accent is below 4.5:1`,
      ).toBeGreaterThanOrEqual(4.5)
      expect(
        contrast(theme.vars['--bg-secondary'], theme.vars['--accent-light']),
        `${theme.name}: --bg-secondary on --accent-light is below 4.5:1`,
      ).toBeGreaterThanOrEqual(4.5)
    }
  })

  it('keeps the filled button readable', async () => {
    // ADR-0082 split the accent into a LINE colour and a FILL colour: in
    // dark mode a line has to be lighter than the ground while a button has
    // to stay dark enough to carry white text. That split is only safe if
    // the fill's own contrast is pinned — otherwise a dark-mode retune can
    // make every primary button unreadable while every other accent check
    // stays green.
    const p = await readPalettes()
    for (const theme of [p.graphiteLight, p.graphiteDark, p.warmLight, p.warmDark]) {
      for (const fill of ['--accent-fill', '--accent-fill-hover']) {
        expect(theme.vars[fill], `${theme.name}: ${fill} is not defined`).toBeTruthy()
        expect(
          contrast(theme.vars['--text-on-accent'], theme.vars[fill]),
          `${theme.name}: --text-on-accent on ${fill} is below WCAG AA 4.5:1`,
        ).toBeGreaterThanOrEqual(4.5)
      }
    }
  })

  it('keeps the text ramp readable on every surface it lands on', async () => {
    const p = await readPalettes()
    for (const theme of [p.graphiteLight, p.graphiteDark, p.warmLight, p.warmDark]) {
      for (const ink of ['--text-primary', '--text-secondary', '--text-tertiary']) {
        for (const surface of TEXT_SURFACES) {
          expect(
            contrast(theme.vars[ink], theme.vars[surface]),
            `${theme.name}: ${ink} on ${surface} is below WCAG AA 4.5:1`,
          ).toBeGreaterThanOrEqual(4.5)
        }
      }
    }
  })

  it('keeps control borders visible enough to identify a control', async () => {
    // --border-default draws button and input boundaries, so WCAG 1.4.11's
    // 3:1 non-text contrast applies to it. The cool grey it replaced
    // managed only 1.52:1 — visible as a hairline, not as a boundary.
    const p = await readPalettes()
    for (const theme of [p.graphiteLight, p.graphiteDark, p.warmLight, p.warmDark]) {
      for (const surface of TEXT_SURFACES) {
        expect(
          contrast(theme.vars['--border-default'], theme.vars[surface]),
          `${theme.name}: --border-default on ${surface} is below 3:1`,
        ).toBeGreaterThanOrEqual(3)
      }
    }
  })

  it('keeps the semantic colours readable on their own soft fields', async () => {
    const p = await readPalettes()
    for (const theme of [p.graphiteLight, p.graphiteDark, p.warmLight, p.warmDark]) {
      for (const sem of ['danger', 'warning', 'info', 'success']) {
        expect(
          contrast(theme.vars[`--${sem}`], theme.vars[`--${sem}-soft`]),
          `${theme.name}: --${sem} on --${sem}-soft is below WCAG AA 4.5:1`,
        ).toBeGreaterThanOrEqual(4.5)
      }
    }
  })
})

describe('preview palette', () => {
  // The appearance picker draws each option as a miniature of the app so
  // the options can be told apart by eye. It cannot read the LIVE palette
  // for that: a swatch has to be able to show a palette that is not the
  // active one. So the preview palette is a catalogue of all four
  // palette × mode combinations, and the catalogue is only honest as long
  // as every value in it equals the live token it depicts.
  const PAIRS: Array<[preview: string, live: string, theme: keyof Palettes]> = [
    ['--preview-graphite-light-page', '--bg-primary', 'graphiteLight'],
    ['--preview-graphite-light-card', '--bg-secondary', 'graphiteLight'],
    ['--preview-graphite-light-edge', '--border-subtle', 'graphiteLight'],
    ['--preview-graphite-light-line', '--text-tertiary', 'graphiteLight'],
    ['--preview-graphite-light-accent', '--accent', 'graphiteLight'],
    ['--preview-graphite-dark-page', '--bg-primary', 'graphiteDark'],
    ['--preview-graphite-dark-card', '--bg-secondary', 'graphiteDark'],
    ['--preview-graphite-dark-edge', '--border-subtle', 'graphiteDark'],
    ['--preview-graphite-dark-line', '--text-tertiary', 'graphiteDark'],
    ['--preview-graphite-dark-accent', '--accent', 'graphiteDark'],
    ['--preview-warm-light-page', '--bg-primary', 'warmLight'],
    ['--preview-warm-light-card', '--bg-secondary', 'warmLight'],
    ['--preview-warm-light-edge', '--border-subtle', 'warmLight'],
    ['--preview-warm-light-line', '--text-tertiary', 'warmLight'],
    ['--preview-warm-light-accent', '--accent', 'warmLight'],
    ['--preview-warm-dark-page', '--bg-primary', 'warmDark'],
    ['--preview-warm-dark-card', '--bg-secondary', 'warmDark'],
    ['--preview-warm-dark-edge', '--border-subtle', 'warmDark'],
    ['--preview-warm-dark-line', '--text-tertiary', 'warmDark'],
    ['--preview-warm-dark-accent', '--accent', 'warmDark'],
  ]

  it('depicts the live palettes, not a copy of them', async () => {
    const p = await readPalettes()
    const catalogue = p.graphiteLight.vars
    for (const [preview, live, themeName] of PAIRS) {
      expect(catalogue[preview], `${preview} is not defined`).toBeTruthy()
      expect(
        catalogue[preview],
        `${preview} no longer matches ${live} in ${themeName} — the swatch would lie about the app`,
      ).toBe(p[themeName].vars[live])
    }
  })

  it('declares the catalogue once, in :root', async () => {
    // The catalogue holds every palette's values, so it must not be
    // re-declared per palette — one list, one place to change.
    const p = await readPalettes()
    for (const theme of [p.graphiteDark, p.warmLight, p.warmDark]) {
      for (const [preview] of PAIRS) {
        expect(theme.vars[preview], `${theme.name} re-declares ${preview}`).toBeUndefined()
      }
    }
  })
})

describe('theme layering', () => {
  it('a palette block overrides colour, display face and radii — never layout', async () => {
    // ADR-0082: the palette owns colour, the display face and the radii.
    // It does NOT own layout or density, so switching palette must not move
    // a single control. A palette block that sets a shell or density
    // token would make "warm" a different app rather than a different
    // skin — which is the thing the split exists to prevent.
    const p = await readPalettes()
    const LAYOUT_TOKENS = [
      '--rail-width', '--rail-collapsed-width', '--topbar-height',
      '--statusbar-height', '--inspector-width', '--inspector-collapsed-width',
      '--row-h', '--control-h', '--control-h-sm',
      '--space-1', '--space-2', '--space-3', '--space-4',
      '--space-5', '--space-6', '--space-7',
      '--text-prose', '--leading-prose',
    ]
    for (const theme of [p.graphiteDark, p.warmLight, p.warmDark]) {
      for (const token of LAYOUT_TOKENS) {
        expect(theme.vars[token], `${theme.name} re-declares the layout token ${token}`).toBeUndefined()
      }
    }
  })

  it('every palette × mode block defines the same token set', async () => {
    // The blocks are overrides, so a token missing from one of them
    // silently falls through to :root — a graphite value showing up in the
    // warm theme. Comparing the SETS (not the values) catches that without
    // pinning a single colour.
    const p = await readPalettes()
    const base = Object.keys(p.graphiteLight.vars).sort()
    for (const theme of [p.graphiteDark, p.warmLight, p.warmDark]) {
      const extra = Object.keys(theme.vars).filter(k => !base.includes(k))
      expect(extra, `${theme.name} declares tokens :root does not`).toEqual([])
    }
    // The mode blocks must cover every colour token :root defines, or a
    // dark-mode surface would inherit a light-mode colour.
    const COLOUR_TOKENS = base.filter(k =>
      /^--(bg|border|text|accent|danger|warning|info|success|shadow|overlay)/.test(k)
      && !k.startsWith('--text-display') && !k.startsWith('--text-title')
      && !k.startsWith('--text-heading') && !k.startsWith('--text-subhead')
      && !k.startsWith('--text-body') && !k.startsWith('--text-small')
      && !k.startsWith('--text-micro') && !k.startsWith('--text-prose')
      && k !== '--text-on-accent' && k !== '--text-danger',
    )
    const missing = COLOUR_TOKENS.filter(k => p.graphiteDark.vars[k] === undefined)
    expect(missing, 'the dark mode does not override these colour tokens').toEqual([])
  })

  it('compact density changes row and control heights, and nothing else', async () => {
    const css = await readRepoFile('src', 'styles', 'design-system', 'tokens.css')
    const compact = cssVars(cssBlock(css, '[data-density="compact"]'))
    expect(Object.keys(compact).sort()).toEqual(['--control-h', '--control-h-sm', '--row-h'])
  })
})

describe('legacy palette', () => {
  // The palette ADR-0037 replaced, one colour at a time: the cold Tailwind
  // blue the app wore as its accent, and the neutral greys it wore
  // everywhere else. Two components kept a hand-kept copy of the old
  // neutrals — the theme-picker swatches and the activity heatmap — and both
  // were showing the user a colour language the product no longer speaks.
  // A grep is the only honest guard against a copy creeping back in: the
  // tokens are the palette, and everything else must refer to them.
  //
  // The graphite palette is neutral grey too, so this list is not "every
  // grey" — it is the specific literals the old palette used. A new
  // neutral has to be a NEW value, not a resurrection of the old one.
  const LEGACY_HEXES = [
    '#2563eb', '#3b82f6', '#60a5fa', '#eff6ff', '#1e3a5f', '#4c8dff',
    'rgba(88, 165, 255',
    '#f0f0ee', '#c8c8c3', '#9a9a94', '#5e5e58',
    '#1a1a1a', '#2a2a2a', '#3a3a3a', '#4a4a4a',
    '#e0ded8', '#6a6a6a', '#949494', '#e8e8e8', '#f5f5f3',
    '#e0e0e0', '#111', '#ddd',
  ]

  /** A literal, matched only when it is not the prefix of a longer hex. */
  function legacyPattern(literal: string): RegExp {
    const escaped = literal.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
    return new RegExp(escaped + '(?![0-9a-f])', 'i')
  }

  async function listUiFiles(): Promise<string[]> {
    const fsName = 'node:' + 'fs'
    const pathName = 'node:' + 'path'
    const procName = 'node:' + 'process'
    const fs = (await import(/* @vite-ignore */ fsName)) as unknown as NodeFs
    const path = (await import(/* @vite-ignore */ pathName)) as unknown as NodePath
    const proc = (await import(/* @vite-ignore */ procName)) as unknown as NodeProcess
    const found: string[] = []
    const walk = (dir: string): void => {
      for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
        const full = path.join(dir, entry.name)
        if (entry.isDirectory()) walk(full)
        // Generated mark geometry: pure path data with no colour tokens.
        // check-brand.mjs gate 5 byte-compares it to the master instead.
        else if (entry.name !== 'brandMarkPaths.ts') found.push(full)
      }
    }
    walk(path.resolve(proc.cwd(), 'src'))
    found.push(path.resolve(proc.cwd(), 'index.html'))
    return found
  }

  // Walks src/ synchronously; under a full parallel run that I/O can exceed
  // vitest's 5s default even when the palette is clean.
  it('is not worn anywhere in the UI', async () => {
    const fsName = 'node:' + 'fs'
    const fs = (await import(/* @vite-ignore */ fsName)) as unknown as NodeFs
    const files = await listUiFiles()
    const offenders: string[] = []
    for (const file of files) {
      if (/\.test\.(ts|tsx)$/.test(file)) continue
      if (!/\.(css|tsx|ts|html)$/.test(file)) continue
      const text = (await fs.readFileSync(file, 'utf8')).toLowerCase()
      for (const hex of LEGACY_HEXES) {
        if (legacyPattern(hex).test(text)) offenders.push(`${file}: ${hex}`)
      }
    }
    expect(
      offenders,
      'the palette ADR-0037 replaced is back in the UI — use the tokens instead',
    ).toEqual([])
  }, 15000)
})
