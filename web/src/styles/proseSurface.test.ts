import { describe, it, expect } from 'vitest'

// The reading surface (ADR-0050 §⑤ 加注 2026-11-16, the Claude-desktop
// reference): rendered documents — markdown bodies, note bodies — set the
// serif prose face (--font-display / --text-prose / --leading-prose). Chat
// answers are scanned, not read: they opt out to the compact sans ramp so a
// full turn fits on screen. UI chrome keeps that compact ramp too. Elements carry
// BOTH the global .markdown-body and a module class at the same specificity
// (0,1,0), so which one wins depends on bundle order — the exact hazard
// semanticInk.test.ts pins for the colour ramp. The reading surfaces resolve
// it by doubling their selector (.body.body); the chrome surfaces opt out the
// same way. This test reads the shipped CSS as text and pins both halves:
// a rule that silently loses its doubling reintroduces an order-dependent
// font, which is invisible in CI and visible on every page.

const fsName = 'node:' + 'fs'
const pathName = 'node:' + 'path'
const procName = 'node:' + 'process'

interface NodeFs {
  readFileSync(p: string, enc: string): string
}
interface NodePath {
  resolve(...p: string[]): string
}
interface NodeProcess {
  cwd(): string
}

async function read(rel: string): Promise<string> {
  const fs = (await import(/* @vite-ignore */ fsName)) as unknown as NodeFs
  const path = (await import(/* @vite-ignore */ pathName)) as unknown as NodePath
  const proc = (await import(/* @vite-ignore */ procName)) as unknown as NodeProcess
  return fs.readFileSync(path.resolve(proc.cwd(), rel), 'utf8')
}

describe('prose reading surface', () => {
  it('the global markdown-body carries the serif prose tokens', async () => {
    const css = await read('src/styles/design-system/typography.css')
    const block = css.match(/\.markdown-body\s*\{([^}]*)\}/)?.[1] ?? ''
    expect(block).toContain('var(--font-display)')
    expect(block).toContain('var(--text-prose)')
    expect(block).toContain('var(--leading-prose)')
  })

  it('the prose tokens sit in the reference band (16-18px, 1.6-1.8)', async () => {
    const css = await read('src/styles/design-system/tokens.css')
    const size = Number(css.match(/--text-prose:\s*(\d+(?:\.\d+)?)px/)?.[1])
    const leading = Number(css.match(/--leading-prose:\s*(\d+(?:\.\d+)?)/)?.[1])
    expect(size).toBeGreaterThanOrEqual(16)
    expect(size).toBeLessThanOrEqual(18)
    expect(leading).toBeGreaterThanOrEqual(1.6)
    expect(leading).toBeLessThanOrEqual(1.8)
  })

  it('every markdown-body carrier resolves the cascade by doubling', async () => {
    // file -> the doubled selector, and which face that block must resolve to.
    // Asserting only "the selector is doubled" left the face itself untested:
    // a chrome surface could drift back to the serif prose ramp with the suite
    // still green. A reading surface inherits the display face (or restates
    // it); a scanned surface must actively opt out to the sans ramp.
    const carriers: Array<[string, RegExp, 'prose' | 'scanned']> = [
      // reading surfaces: serif prose wins, deterministically
      ['src/pages/wiki/WikiDetail.module.css', /^\.body\.body\s*\{([^}]*)\}/m, 'prose'],
      ['src/components/NoteSection.module.css', /^\.body\.body\s*\{([^}]*)\}/m, 'prose'],
      // chrome surfaces: the compact sans wins, deterministically
      ['src/pages/home/HomeKnowledgeAssistant.module.css', /^\.markdownText\.markdownText\s*\{([^}]*)\}/m, 'scanned'],
      ['src/pages/knowledge/KnowledgeCard.module.css', /^\.snippet\.snippet\s*\{([^}]*)\}/m, 'scanned'],
      ['src/pages/project/ProjectOverviewSection.module.css', /^\.readme\.readme\s*\{([^}]*)\}/m, 'scanned'],
      ['src/pages/Review.module.css', /^\.body\.body\s*\{([^}]*)\}/m, 'scanned'],
    ]
    for (const [file, pattern, face] of carriers) {
      const css = await read(file)
      const block = css.match(pattern)?.[1]
      expect(
        block,
        `${file} must double the selector that shares an element with .markdown-body`,
      ).toBeTruthy()
      if (face === 'scanned') {
        expect(
          block,
          `${file} is scanned, not read: it must opt out to the sans ramp`,
        ).toContain('font-family: var(--font-sans)')
      } else {
        expect(
          block,
          `${file} is a reading surface: it must not opt out of the prose face`,
        ).not.toContain('var(--font-sans)')
      }
    }
  })
})
