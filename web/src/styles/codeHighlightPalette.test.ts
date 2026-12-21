import { describe, it, expect } from 'vitest'

// The code-block colour bug, twice:
//  1) markdown.ts imported BOTH github.css and github-dark.css; the dark one
//     loaded last and overwrote every token colour.
//  2) The code panel is ALWAYS a dark ink surface (typography.css: pre's
//     background is --text-primary in light theme, --bg-primary in dark).
//     Painting tokens with github's DARK-ink palette (#24292e) on that dark
//     panel made the code nearly invisible ("一片漆黑").
// The fix: no third-party theme import; --code-* token colours in markdown.css
// are a SINGLE light-on-dark palette shared by both themes. Pinned here.
//
// CSS is read through a runtime-assembled dynamic import (glob('?raw')
// yields empty strings for .css under vitest). The specifier is assembled at
// runtime so tsc needs no @types/node — same pattern as semanticInk.test.ts.
const fsName = 'node:' + 'fs'
const pathName = 'node:' + 'path'
const procName = 'node:' + 'process'
interface NodeFs { readFileSync(p: string, enc: string): string }
interface NodePath { resolve(...p: string[]): string; join(...p: string[]): string }
interface NodeProcess { cwd(): string }

async function read(name: string): Promise<string> {
  const fs = (await import(/* @vite-ignore */ fsName)) as unknown as NodeFs
  const path = (await import(/* @vite-ignore */ pathName)) as unknown as NodePath
  const proc = (await import(/* @vite-ignore */ procName)) as unknown as NodeProcess
  return fs.readFileSync(path.resolve(proc.cwd(), 'src', name), 'utf8')
}

describe('code block highlighting palette', () => {
  it('does not import a bundled highlight.js theme stylesheet', async () => {
    const md = await read('utils/markdown.ts')
    expect(md).not.toMatch(/highlight\.js\/styles\//)
  })

  it('uses a light-on-dark token palette (code panel is a dark surface)', async () => {
    const css = await read('styles/design-system/features/markdown.css')
    const tokens = [
      '--code-keyword', '--code-entity', '--code-constant', '--code-string',
      '--code-builtin', '--code-comment', '--code-tag', '--code-subst',
    ]
    const defs = css.slice(css.indexOf('.markdown-body {'), css.indexOf('.markdown-body .hljs-doctag'))
    for (const token of tokens) expect(defs, token).toContain(`${token}:`)
    // The default ink must be LIGHT (#e6edf3), not github's dark #24292e.
    expect(defs).toContain('--code-subst: #e6edf3')
    expect(defs).not.toContain('#24292e')
    // One palette only: no per-theme override that could reintroduce dark ink.
    expect(css).not.toMatch(/\[data-theme="dark"\] \.markdown-body \{[\s\S]*?--code-/)
  })

  it('keeps the code panel itself a dark surface in both themes', async () => {
    const typo = await read('styles/design-system/typography.css')
    expect(typo).toMatch(/\.markdown-body pre \{[^}]*background: var\(--text-primary\)/)
    expect(typo).toMatch(/\[data-theme="dark"\] \.markdown-body pre \{[^}]*background: var\(--bg-primary\)/)
  })

  it('applies token variables to the hljs classes the highlighter emits', async () => {
    const css = await read('styles/design-system/features/markdown.css')
    for (const cls of ['hljs-keyword', 'hljs-string', 'hljs-comment', 'hljs-title', 'hljs-attr']) {
      expect(css).toContain(`.${cls}`)
    }
    expect(css).toMatch(/\.markdown-body pre code\.hljs \{[^}]*color: var\(--code-subst\)/)
  })
})
