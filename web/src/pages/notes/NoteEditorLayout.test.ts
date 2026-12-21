// @vitest-environment jsdom
// Layout guards for the note edit surface. CSS geometry is invisible to
// jsdom, so these invariants are pinned against the stylesheet/component text
// (same pattern as SideRail.test.tsx's chrome guards).
import { describe, expect, it } from 'vitest'

const fsName = 'node:' + 'fs'
const pathName = 'node:' + 'path'
const procName = 'node:' + 'process'
interface NodeFs { readFileSync(p: string, enc: string): string }
interface NodePath { resolve(...p: string[]): string; join(...p: string[]): string }
interface NodeProcess { cwd(): string }

async function read(rel: string): Promise<string> {
  const fs = (await import(/* @vite-ignore */ fsName)) as unknown as NodeFs
  const path = (await import(/* @vite-ignore */ pathName)) as unknown as NodePath
  const proc = (await import(/* @vite-ignore */ procName)) as unknown as NodeProcess
  return fs.readFileSync(path.resolve(proc.cwd(), 'src', rel), 'utf8')
}

// Slice a CSS rule body by its selector, up to the first closing brace.
function rule(css: string, selector: string): string {
  const at = css.indexOf(selector)
  if (at < 0) return ''
  return css.slice(at, css.indexOf('}', at))
}

describe('note editor layout', () => {
  it('widens only the editing surface; reading keeps the prose measure', async () => {
    const css = await read('pages/notes/NoteDetail.module.css')
    const page = rule(css, '.page {') // exact base rule (the editing rule is .page[data-editing])
    expect(page).toMatch(/max-width: 820px/)
    const editing = rule(css, '.page[data-editing] {')
    expect(editing).toMatch(/max-width: 1140px/)
    // The page must publish the editing state for the CSS selector to match.
    const tsx = await read('pages/notes/NoteDetail.tsx')
    expect(tsx).toMatch(/data-editing=\{editing \|\| undefined\}/)
  })

  it('uses a single-column WYSIWYG surface with an append mode', async () => {
    const css = await read('components/notes/NoteEditor.module.css')
    const split = rule(css, '.noteEditorSplit {')
    // No side-by-side preview any more: the split is one writing surface.
    expect(split).toMatch(/display: block/)
    expect(split).not.toMatch(/grid-template-columns/)
    const tsx = await read('components/notes/NoteEditor.tsx')
    expect(tsx).toMatch(/WysiwygEditor/)
    expect(tsx).toMatch(/appendOnly/)
    // Append mode is wired from the note page, with an exit path.
    const detail = await read('pages/notes/NoteDetail.tsx')
    expect(detail).toMatch(/startAppend/)
    expect(detail).toMatch(/appendOnly=\{appendMode\}/)
  })

  it('reveals block controls on hover/focus and writes in prose typography', async () => {
    const css = await read('components/BlockEditor.module.css')
    // The hover rules earlier also contain ".blockActions {"; the base
    // definition (position:absolute ...) is the last occurrence.
    const actions = css.slice(css.lastIndexOf('.blockActions {'))
    expect(actions.slice(0, actions.indexOf('}'))).toMatch(/opacity: 0/)
    expect(css).toMatch(/\.blockItem:hover \.blockActions[\s\S]*?opacity: 1/)
    expect(css).toMatch(/\.blockItem:focus-within \.blockActions[\s\S]*?opacity: 1/)
    // Typora alignment: no input chrome, prose font + measure, focus cue is
    // a left edge, not a full box.
    const input = css.slice(css.indexOf('.blockInput.blockInput {'))
    const inputBlock = input.slice(0, input.indexOf('}'))
    expect(inputBlock).toMatch(/font-family: var\(--font-display\)/)
    expect(inputBlock).toMatch(/max-width: 72ch/)
    expect(inputBlock).toMatch(/border: none/)
    const tsx = await read('components/BlockEditor.tsx')
    expect(tsx).toMatch(/rows=\{blockRows\(block\)\}/)
  })

  it('makes the WYSIWYG edit box share the rendered prose box exactly', async () => {
    const css = await read('components/notes/WysiwygEditor.module.css')
    const input = css.slice(css.indexOf('.blockInput.blockInput {'))
    const inputBlock = input.slice(0, input.indexOf('}'))
    const rendered = css.slice(css.indexOf('.blockRendered {'))
    const renderedBlock = rendered.slice(0, rendered.indexOf('}'))
    // Both states use the same font/size/leading/measure — no jump on click.
    for (const prop of ['font-family: var(--font-display)', 'font-size: var(--text-prose)', 'line-height: var(--leading-prose)', 'max-width: 72ch']) {
      expect(inputBlock, `edit ${prop}`).toContain(prop)
      expect(renderedBlock, `render ${prop}`).toContain(prop)
    }
    // The live block is a faint band + left edge, NOT a full border box.
    expect(css).toMatch(/\.blockEditing \{[\s\S]*?border-left-color: var\(--accent\)/)
  })
})
