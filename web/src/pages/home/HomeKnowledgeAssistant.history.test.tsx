// @vitest-environment jsdom
//
// The console's own feed is not context by itself: each ask is a fresh model
// call, so a follow-up only has something to refer to if the panel sends the
// earlier exchanges WITH it. These pin what travels, what does not, and that
// the composer stops advertising continuity when there is none.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, screen, waitFor } from '@testing-library/react'
import { renderReady } from '../../test/renderReady'

vi.mock('../../api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api/client')>()
  return {
    ...actual,
    getConfig: vi.fn(),
    listAllTags: vi.fn(),
    askAIWithEvidenceStream: vi.fn(),
    searchAll: vi.fn(),
  }
})

const mockT = (_key: string, opts?: { defaultValue?: string }) => opts?.defaultValue ?? _key
vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: mockT }) }))

import { getConfig, listAllTags, askAIWithEvidenceStream } from '../../api/client'
import HomeKnowledgeAssistant, {
  ASK_HISTORY_TURNS,
  askHistoryFromDialogue,
  type DialogueMessage,
} from './HomeKnowledgeAssistant'

const mockConfig = vi.mocked(getConfig)
const mockAsk = vi.mocked(askAIWithEvidenceStream)

function turn(over: Partial<DialogueMessage> = {}): DialogueMessage {
  return { id: 'm', role: 'user', content: 'q', timestamp: '10:00', kind: 'ask', ...over }
}

beforeEach(() => {
  vi.clearAllMocks()
  mockConfig.mockResolvedValue({
    config: { ai_chat_base_url: 'http://localhost/v1', ai_chat_model: 'm' },
    scan_roots: [],
  })
  vi.mocked(listAllTags).mockResolvedValue([])
  mockAsk.mockImplementation((_pid, question, _history, handlers) => {
    handlers.onDone({
      reply: `answer to ${question}`,
      evidence: { items: [], dropped: 0, elapsed_ms: 1, truncated: false },
      truncated: false,
    })
    return () => {}
  })
})

describe('askHistoryFromDialogue', () => {
  it('pairs each answered ask turn with the question above it', () => {
    const history = askHistoryFromDialogue(
      [
        turn({ id: 'u1', content: 'why 503?' }),
        turn({ id: 'a1', role: 'assistant', content: 'it retries' }),
        turn({ id: 'u2', content: 'and staging?' }),
        turn({ id: 'a2', role: 'assistant', content: 'same budget' }),
      ],
      0,
    )
    expect(history).toEqual([
      { question: 'why 503?', answer: 'it retries' },
      { question: 'and staging?', answer: 'same budget' },
    ])
  })

  it('leaves out what the model did not say', () => {
    const history = askHistoryFromDialogue(
      [
        turn({ id: 'u1', content: 'find the note', kind: 'search' }),
        turn({ id: 'a1', role: 'assistant', content: 'hit list', kind: 'search' }),
        turn({ id: 'u2', content: 'retry budget' }),
        // A labelled keyword fallback is a match list, not a conclusion.
        turn({ id: 'a2', role: 'assistant', content: 'matches', localFallback: true }),
        turn({ id: 'u3', content: 'why 503?' }),
        turn({ id: 'a3', role: 'assistant', content: 'still forming', isStreaming: true }),
      ],
      0,
    )
    expect(history).toEqual([])
  })

  it('does not hand another project’s exchange to a scoped follow-up', () => {
    const history = askHistoryFromDialogue(
      [
        turn({ id: 'u1', content: 'why 503?', scopeProjectId: 9 }),
        turn({ id: 'a1', role: 'assistant', content: 'its gateway', scopeProjectId: 9 }),
        turn({ id: 'u2', content: 'and here?', scopeProjectId: 137 }),
        turn({ id: 'a2', role: 'assistant', content: 'different stack', scopeProjectId: 137 }),
      ],
      137,
    )
    expect(history).toEqual([{ question: 'and here?', answer: 'different stack' }])
  })

  it('keeps the tail, so the oldest exchanges are the ones dropped', () => {
    const messages: DialogueMessage[] = []
    for (let i = 0; i < ASK_HISTORY_TURNS + 3; i++) {
      messages.push(turn({ id: `u${i}`, content: `q${i}` }))
      messages.push(turn({ id: `a${i}`, role: 'assistant', content: `a${i}` }))
    }
    const history = askHistoryFromDialogue(messages, 0)
    expect(history).toHaveLength(ASK_HISTORY_TURNS)
    expect(history[0].question).toBe('q3')
    expect(history[history.length - 1].question).toBe(`q${ASK_HISTORY_TURNS + 2}`)
  })

  it('uses the recorded question of a continued answer, not the synthetic prompt', () => {
    const history = askHistoryFromDialogue(
      [
        turn({ id: 'u1', content: 'why 503?' }),
        turn({
          id: 'a1',
          role: 'assistant',
          content: 'picked up mid-sentence',
          question: 'why 503?',
        }),
      ],
      0,
    )
    expect(history).toEqual([{ question: 'why 503?', answer: 'picked up mid-sentence' }])
  })
})

describe('the console continues its own conversation', () => {
  async function ask(question: string) {
    fireEvent.change(screen.getByRole('textbox'), { target: { value: question } })
    fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })
    await screen.findByText(`answer to ${question}`)
  }

  it('sends the first exchange with the second question', async () => {
    await renderReady(
      <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={vi.fn()} />,
    )
    await ask('why 503?')
    expect(mockAsk.mock.calls[0][2]).toEqual([])

    await ask('and staging?')
    expect(mockAsk.mock.calls[1][2]).toEqual([{ question: 'why 503?', answer: 'answer to why 503?' }])
  })

  it('says in the composer that the next question continues, and stops after 清空', async () => {
    await renderReady(
      <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={vi.fn()} />,
    )
    // Idle: the first question has nothing behind it.
    expect(screen.getByRole('textbox').getAttribute('placeholder')).toBe('问点什么…')

    await ask('why 503?')
    expect(screen.getByRole('textbox').getAttribute('placeholder')).toBe('继续追问…')

    fireEvent.click(screen.getByRole('button', { name: /清空/ }))
    await waitFor(() => {
      expect(screen.getByRole('textbox').getAttribute('placeholder')).toBe('问点什么…')
    })
    // And the next question really is a first question.
    await ask('unrelated')
    expect(mockAsk.mock.calls[mockAsk.mock.calls.length - 1][2]).toEqual([])
  })
})
