import { describe, it, expect } from 'vitest'

// The code-block colour bug: markdown.ts imported BOTH github.css and
// github-dark.css, and the dark one loaded last, overwriting every token colour
// with its pale-on-dark palette. Our code background is transparent, so on the
// light theme those pale tokens sat on a pale background and were unreadable.
// The fix moves token colours into --code-* variables painted by markdown.css,
// following [data-theme]. Two invariants are pinned here so neither half of
// the fix silently regresses: no third-party theme import, and a complete
// light+dark token palette.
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

  it('defines every token colour variable in both themes', async () => {
    const css = await read('styles/design-system/features/markdown.css')
    const tokens = [
      '--code-keyword', '--code-entity', '--code-constant', '--code-string',
      '--code-builtin', '--code-comment', '--code-tag', '--code-subst',
    ]
    // Slice the two variable blocks by the keyword line each one contains,
    // not by the first `[data-theme="dark"]` in the file — callout rules use
    // that selector earlier and would make the "light" slice empty.
    const lightAt = css.indexOf('--code-keyword: #d73a49')
    const darkAt = css.indexOf('--code-keyword: #ff7b72')
    expect(lightAt, 'light palette block').toBeGreaterThan(-1)
    expect(darkAt, 'dark palette block').toBeGreaterThan(-1)
    const light = css.slice(lightAt, darkAt)
    const dark = css.slice(darkAt)
    for (const token of tokens) {
      expect(light, `light ${token}`).toContain(`${token}:`)
      expect(dark, `dark ${token}`).toContain(`${token}:`)
    }
  })

  it('applies token variables to the hljs classes the highlighter emits', async () => {
    const css = await read('styles/design-system/features/markdown.css')
    for (const cls of ['hljs-keyword', 'hljs-string', 'hljs-comment', 'hljs-title', 'hljs-attr']) {
      expect(css).toContain(`.${cls}`)
    }
    expect(css).toMatch(/\.markdown-body pre code\.hljs \{[^}]*color: var\(--code-subst\)/)
  })
})
