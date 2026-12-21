// @vitest-environment jsdom
// WysiwygEditor guards: block splitting keeps code fences whole, and append
// mode concatenates to the ORIGINAL value verbatim without rewriting it.
import { describe, expect, it, vi, beforeAll } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import i18n from '../../i18n'

vi.mock('../../utils/markdown', () => ({
  renderMarkdownAsync: vi.fn(async (text: string) => `<p>${text}</p>`),
}))

vi.mock('../../api/endpoints', () => ({ suggestWikiLinks: vi.fn(async () => []) }))

beforeAll(async () => { await i18n.changeLanguage('zh-CN') })

// The split/join functions are module-private; pin the observable behaviour:
// append mode never calls onChange until the user commits, and the committed
// value is original + separator + appended text.
import WysiwygEditor from './WysiwygEditor'

describe('WysiwygEditor append mode', () => {
  it('renders the original read-only and appends only new text to the end', async () => {
    const original = '第一段\n\n第二段'
    const onChange = vi.fn()
    render(<WysiwygEditor value={original} onChange={onChange} appendOnly />)

    // Original blocks are shown, none editable.
    expect(await screen.findByText('第一段', { exact: false })).toBeTruthy()
    expect(screen.getByText('第二段', { exact: false })).toBeTruthy()

    // No onChange from merely rendering the frozen original.
    expect(onChange).not.toHaveBeenCalled()

    const box = screen.getByPlaceholderText('输入要追加的内容…') as HTMLTextAreaElement
    fireEvent.change(box, { target: { value: '新增的第三段' } })
    fireEvent.click(screen.getByText('追加到末尾'))

    // The committed value keeps the original BYTE-FOR-BYTE and only adds text.
    expect(onChange).toHaveBeenCalledTimes(1)
    const committed = onChange.mock.calls[0][0] as string
    expect(committed.startsWith(original)).toBe(true)
    expect(committed).toBe(original + '\n\n' + '新增的第三段')
  })

  it('does not reformat the original when it already ends with a blank line', async () => {
    const original = '正文\n\n'
    const onChange = vi.fn()
    render(<WysiwygEditor value={original} onChange={onChange} appendOnly />)
    const box = (await screen.findByPlaceholderText('输入要追加的内容…')) as HTMLTextAreaElement
    fireEvent.change(box, { target: { value: 'X' } })
    fireEvent.click(screen.getByText('追加到末尾'))
    const committed = onChange.mock.calls[0][0] as string
    // No extra blank line inserted: original already ended with \n\n.
    expect(committed).toBe('正文\n\n' + 'X')
  })
})
