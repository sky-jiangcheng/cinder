// WysiwygEditor — a lightweight "edit what you see" Markdown editor.
//
// Typora's essence: prose renders as you write; only the paragraph under the
// cursor shows raw Markdown, everything else shows formatted. This component
// gets that feel WITHOUT a heavy WYSIWYG dependency — content is split into
// blocks on blank lines (code fences kept whole), each block renders through
// renderMarkdownAsync (mermaid / highlight / math aware) when idle, and turns
// into a textarea when clicked. Plain Markdown stays the stored format.
//
// Two modes:
//   - normal: every block is clickable/editable; "+ new paragraph" appends one.
//   - appendOnly: existing blocks render read-only and a single box at the end
//     writes NEW text only — the original is never rewritten. Used by the
//     note page's "追加" action for logs / progressive notes.

import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { renderMarkdownAsync } from '../../utils/markdown'
import s from './WysiwygEditor.module.css'

interface Block {
  id: number
  text: string
}

const FENCE = /^ {0,3}(```+|~~~+)/

// Split on blank lines; a fenced code block (which may contain blank lines)
// is kept as one block. Block text is trimmed — Markdown treats blank-line
// spacing as layout, so normalising to a single blank line between blocks is
// lossless for rendering.
function splitBlocks(src: string): Block[] {
  if (!src) return []
  const out: Block[] = []
  let cur: string[] = []
  let inFence = false
  let id = 0
  const flush = () => {
    const text = cur.join('\n').trim()
    if (text) out.push({ id: id++, text })
    cur = []
  }
  for (const line of src.split('\n')) {
    if (FENCE.test(line)) { inFence = !inFence; cur.push(line); continue }
    if (!inFence && line.trim() === '') { flush(); continue }
    cur.push(line)
  }
  flush()
  return out
}

function joinBlocks(blocks: Block[]): string {
  return blocks.map(b => b.text.trim()).filter(Boolean).join('\n\n')
}

// Size an editing block to its content so a long paragraph is not crammed into
// two scrollable lines. CJK glyphs are ~2 columns wide; the editor canvas is
// wide but capped at a comfortable measure, so ~80 units per line is a good
// estimate. Code blocks start taller. Hard-capped so a pasted wall of text
// cannot blow up the page.
function blockRows(text: string): number {
  const units = (line: string) =>
    [...line].reduce((n, ch) => n + (/[\u2e80-\uffff]/.test(ch) ? 2 : 1), 0)
  const lines = text.split('\n').reduce(
    (n, line) => n + Math.max(1, Math.ceil(units(line) / 80)), 0)
  return Math.max(4, Math.min(lines + 1, 30))
}

interface Props {
  value: string
  onChange: (value: string) => void
  appendOnly?: boolean
  placeholder?: string
}

export default function WysiwygEditor({ value, onChange, appendOnly = false, placeholder }: Props) {
  const { t } = useTranslation()
  const [blocks, setBlocks] = useState<Block[]>(() => splitBlocks(value))
  const [editingId, setEditingId] = useState<number | null>(null)
  const [html, setHtml] = useState<Record<number, string>>({})
  const [appendText, setAppendText] = useState('')
  const nextId = useRef(1000)

  // Follow external value changes (note reload / append commit) without
  // clobbering the caret while typing: our own edits keep value === join().
  useEffect(() => {
    if (joinBlocks(blocks) !== value) {
      setBlocks(splitBlocks(value)) // eslint-disable-line react-hooks/set-state-in-effect
      setEditingId(null)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value])

  // Render every non-editing block through the full Markdown pipeline.
  useEffect(() => {
    let cancelled = false
    const targets = blocks.filter(b => b.id !== editingId)
    void Promise.all(targets.map(async b => {
      try { return [b.id, await renderMarkdownAsync(b.text)] as const }
      catch { return [b.id, ''] as const }
    })).then(pairs => {
      if (cancelled) return
      setHtml(prev => {
        const next = { ...prev }
        for (const [id, h] of pairs) next[id] = h
        return next
      })
    })
    return () => { cancelled = true }
  }, [blocks, editingId])

  const updateBlock = (id: number, text: string) => {
    const next = blocks.map(b => (b.id === id ? { ...b, text } : b))
    setBlocks(next)
    onChange(joinBlocks(next))
  }

  const addParagraph = () => {
    const id = nextId.current++
    setBlocks(prev => [...prev, { id, text: '' }])
    setEditingId(id)
  }

  // Append mode works off the ORIGINAL value verbatim, so not one byte of the
  // existing note changes — only new text is concatenated at the end.
  const commitAppend = () => {
    if (!appendText.trim()) return
    const sep = value && !/\n\n$/.test(value) ? '\n\n' : ''
    onChange(value + sep + appendText.trim())
    setAppendText('')
  }

  return (
    <div className={s.editor} data-append={appendOnly || undefined}>
      {blocks.map(b => {
        const isEditing = !appendOnly && editingId === b.id
        return (
          <div
            key={b.id}
            className={`${s.block} ${isEditing ? s.blockEditing : ''} ${appendOnly ? s.blockReadonly : ''}`}
            onClick={() => { if (!appendOnly && !isEditing) setEditingId(b.id) }}
          >
            {isEditing ? (
              <textarea
                autoFocus
                className={`form-input ${s.blockInput}`}
                value={b.text}
                onChange={e => updateBlock(b.id, e.target.value)}
                onBlur={() => setEditingId(null)}
                onKeyDown={e => { if (e.key === 'Escape') setEditingId(null) }}
                rows={blockRows(b.text)}
              />
            ) : (
              <div
                className={`${s.blockRendered} markdown-body`}
                dangerouslySetInnerHTML={{ __html: html[b.id] ?? '' }}
              />
            )}
          </div>
        )
      })}

      {!appendOnly && (
        <button type="button" className={s.addBlock} onClick={addParagraph}>
          <span aria-hidden="true">+</span> {t('wysiwyg.newParagraph')}
        </button>
      )}

      {appendOnly && (
        <div className={s.appendZone}>
          <div className={s.appendLabel}>{t('wysiwyg.appendHint')}</div>
          <textarea
            autoFocus
            className={`form-input ${s.appendInput}`}
            value={appendText}
            onChange={e => setAppendText(e.target.value)}
            placeholder={placeholder || t('wysiwyg.appendPlaceholder')}
            rows={6}
          />
          <button
            type="button"
            className="btn btn-primary btn-sm"
            onClick={commitAppend}
            disabled={!appendText.trim()}
          >
            {t('wysiwyg.appendCommit')}
          </button>
        </div>
      )}
    </div>
  )
}
