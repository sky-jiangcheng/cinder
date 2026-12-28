// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { act, fireEvent, screen } from '@testing-library/react'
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

const mockT = (key: string, opts?: { defaultValue?: string }) => opts?.defaultValue ?? key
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

async function ask() {
  await renderReady(
    <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={vi.fn()} />,
  )
  const input = screen.getByRole('textbox')
  fireEvent.change(input, { target: { value: '昨天提交了多少行' } })
  fireEvent.keyDown(input, { key: 'Enter' })
}

// The first byte can hang while the model thinks. The composer must not just
// spin dots forever — it names the phase and switches to "generating" as soon
// as the first delta or tool call arrives, so a silent wait is legible.
describe('HomeKnowledgeAssistant ask stages', () => {
  it('names the pre-first-token phase, then switches once a delta arrives', async () => {
    let emitDelta: ((s: string) => void) | null = null
    mockAsk.mockImplementation((_pid, _q, _h, handlers) => {
      emitDelta = handlers.onDelta
      return () => {}
    })

    await ask()
    expect(await screen.findByText(/home\.askPreparing/)).toBeTruthy()

    act(() => emitDelta?.('昨天一共 371 行。'))
    expect(await screen.findByText('昨天一共 371 行。')).toBeTruthy()
    expect(screen.queryByText(/home\.askPreparing/)).toBeNull()
  })

  it('switches to generating on the first tool call before any prose delta', async () => {
    let emitTool: ((id: string, name: string, args: string) => void) | null = null
    mockAsk.mockImplementation((_pid, _q, _h, handlers) => {
      emitTool = handlers.onToolCall
      return () => {}
    })

    await ask()
    expect(await screen.findByText(/home\.askPreparing/)).toBeTruthy()

    act(() => emitTool?.('call_1', 'grep_code', '{"pattern":"api/v1"}'))
    expect(await screen.findByText(/home\.answerGenerating/)).toBeTruthy()
  })

  it('offers the model switch on an interrupted ask', async () => {
    const onGoToSettings = vi.fn()
    mockAsk.mockImplementation((_pid, _q, _h, handlers) => {
      handlers.onError(new Error('no response from the model: no content or tool call within 60s'))
      return () => {}
    })

    await renderReady(
      <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={onGoToSettings} />,
    )
    fireEvent.change(screen.getByRole('textbox'), { target: { value: '昨天提交了多少行' } })
    fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })

    const buttons = await screen.findAllByText('home.adjustModel')
    expect(buttons.length).toBeGreaterThan(0)
    fireEvent.click(buttons[0])
    expect(onGoToSettings).toHaveBeenCalled()
  })
})
