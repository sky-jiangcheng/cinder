// @vitest-environment jsdom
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
    recordAnswerFeedback: vi.fn(),
  }
})

const mockT = (_key: string, opts?: { defaultValue?: string }) => opts?.defaultValue ?? _key
vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: mockT }) }))

import { getConfig, listAllTags, askAIWithEvidenceStream, recordAnswerFeedback } from '../../api/client'
import HomeKnowledgeAssistant from './HomeKnowledgeAssistant'

const mockConfig = vi.mocked(getConfig)
const mockAsk = vi.mocked(askAIWithEvidenceStream)
const mockFeedback = vi.mocked(recordAnswerFeedback)

beforeEach(() => {
  vi.clearAllMocks()
  mockConfig.mockResolvedValue({
    config: { ai_chat_base_url: 'http://localhost/v1', ai_chat_model: 'm' },
    scan_roots: [],
  })
  vi.mocked(listAllTags).mockResolvedValue([])
  mockAsk.mockImplementation((_pid, _question, _history, handlers) => {
    handlers.onDone({
      reply: '这是答案',
      evidence: {
        items: [{
          ref: 'P1', type: 'page', id: 12, title: 'ADR', kind: 'adr',
          snippet: 'evidence', rank: 1,
        }],
        dropped: 0,
        elapsed_ms: 1,
        truncated: false,
      },
    })
    return () => {}
  })
  mockFeedback.mockResolvedValue()
})

async function askAndGetAnswer() {
  await renderReady(
    <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={vi.fn()} />,
  )
  fireEvent.change(screen.getByRole('textbox'), { target: { value: '反馈回流' } })
  fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })
  await screen.findByText('这是答案')
}

describe('answer feedback', () => {
  it('records the vote with the question and the cited evidence', async () => {
    await askAndGetAnswer()
    fireEvent.click(screen.getByRole('button', { name: '有帮助' }))

    await waitFor(() => {
      expect(mockFeedback).toHaveBeenCalledWith('反馈回流', '这是答案', 1, ['page:12'])
    })
    expect(screen.getByRole('button', { name: '有帮助' }).getAttribute('aria-pressed')).toBe('true')
  })

  it('does not flip the button when the backend rejects the vote', async () => {
    mockFeedback.mockRejectedValueOnce(new Error('offline'))
    await askAndGetAnswer()
    fireEvent.click(screen.getByRole('button', { name: '没帮助' }))

    await waitFor(() => expect(mockFeedback).toHaveBeenCalledTimes(1))
    expect(screen.getByRole('button', { name: '没帮助' }).getAttribute('aria-pressed')).toBe('false')
  })
})
