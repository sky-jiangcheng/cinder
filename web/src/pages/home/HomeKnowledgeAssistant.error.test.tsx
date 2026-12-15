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

// The mock mirrors the two keys this page actually renders (the real values
// live in locales/*/common.json; `home.askInterrupted` interpolates the error).
const mockT = (key: string, opts?: { defaultValue?: string; error?: string }) => {
  if (key === 'home.askInterrupted') return `回答中断：${opts?.error ?? ''}`
  if (key === 'home.retryAsk') return '重试'
  return opts?.defaultValue ?? key
}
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
})

// The 2026-12-15 desktop incident: a gateway reset killed the stream mid-round
// — the preamble had streamed, no tool_call event ever fired, and the panel
// kept the partial as if it were the complete answer (79 字, no failure
// marker, no way forward). The failure must ride ON the message (strip +
// retry), not only on a toast that vanishes.
describe('HomeKnowledgeAssistant interrupted ask', () => {
  it('marks a mid-stream death as failed and retries the same question', async () => {
    mockAsk.mockImplementation((_projectId, _question, _history, handlers) => {
      // Round one died mid-stream: the preamble streamed, the call never ran.
      handlers.onDelta('关键线索找到了。我看下证件构建逻辑。')
      handlers.onError(new Error('read tcp: connection reset by peer'))
      return () => {}
    })

    await renderReady(
      <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={vi.fn()} />,
    )
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'CBiMoney 主证件标识' } })
    fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })

    expect(await screen.findByText(/回答中断/)).toBeTruthy()
    expect(screen.getByText(/connection reset by peer/)).toBeTruthy()
    // The partial text survives, but the failure is attached to the message.
    expect(screen.getByText(/关键线索找到了/)).toBeTruthy()

    fireEvent.click(screen.getByText('重试'))
    expect(mockAsk).toHaveBeenCalledTimes(2)
    expect(mockAsk.mock.calls[1][1]).toBe('CBiMoney 主证件标识')
  })

  it('falls back to the failure text when the body was reset empty', async () => {
    mockAsk.mockImplementation((_projectId, _question, _history, handlers) => {
      // Round one completed, the tool_call event reset the visible body, and
      // THEN the ask died: nothing readable is left to keep.
      handlers.onDelta('让我查一下。')
      handlers.onToolCall('c1', 'grep_code')
      handlers.onError(new Error('boom'))
      return () => {}
    })

    await renderReady(
      <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={vi.fn()} />,
    )
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'q' } })
    fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })

    expect(await screen.findByText(/请求失败: boom/)).toBeTruthy()
    // Nothing streamed since the reset, so there is no partial to retry
    // from — no strip.
    expect(screen.queryByText(/回答中断/)).toBeNull()
  })

  it('shows the failure text when nothing streamed at all', async () => {
    mockAsk.mockImplementation((_projectId, _question, _history, handlers) => {
      handlers.onError(new Error('boom'))
      return () => {}
    })

    await renderReady(
      <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={vi.fn()} />,
    )
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'q' } })
    fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })

    expect(await screen.findByText(/请求失败: boom/)).toBeTruthy()
    expect(screen.queryByText(/回答中断/)).toBeNull()
  })
})
