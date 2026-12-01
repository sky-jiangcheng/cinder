// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { fireEvent, screen } from '@testing-library/react'
import { renderReady } from '../../test/renderReady'

vi.mock('../../api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api/client')>()
  return {
    ...actual,
    getConfig: vi.fn(),
    listAllTags: vi.fn(),
    askAIWithEvidenceStream: vi.fn(),
  }
})

const mockT = (_key: string, opts?: { defaultValue?: string }) => opts?.defaultValue ?? _key
vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: mockT }) }))

import { getConfig, listAllTags, askAIWithEvidenceStream } from '../../api/client'
import HomeKnowledgeAssistant from './HomeKnowledgeAssistant'

const mockConfig = vi.mocked(getConfig)
const mockAsk = vi.mocked(askAIWithEvidenceStream)

beforeEach(() => {
  vi.clearAllMocks()
  mockConfig.mockResolvedValue({
    config: { ai_chat_base_url: 'http://localhost/v1', ai_chat_model: 'm' },
    scan_roots: [],
  })
  vi.mocked(listAllTags).mockResolvedValue([])
  mockAsk.mockImplementation((_projectId, _question, _history, handlers) => {
    handlers.onDone({
      reply: 'P0（必须修复）：Job 中 `',
      evidence: { items: [], dropped: 0, elapsed_ms: 1, truncated: true },
      truncated: true,
    })
    return () => {}
  })
})

describe('HomeKnowledgeAssistant truncated answer', () => {
  it('labels a length-limited answer and can continue from the partial text', async () => {
    await renderReady(
      <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={vi.fn()} />,
    )

    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'handoff' } })
    fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })

    expect(await screen.findByText('回答因长度上限被截断')).toBeTruthy()
    fireEvent.click(screen.getByText('继续生成'))

    expect(mockAsk).toHaveBeenCalledTimes(2)
    const secondPrompt = mockAsk.mock.calls[1][1]
    expect(secondPrompt).toContain('Partial answer:')
    expect(secondPrompt).toContain('P0（必须修复）')
    expect(screen.getByText('继续上一条回答')).toBeTruthy()
  })
})
