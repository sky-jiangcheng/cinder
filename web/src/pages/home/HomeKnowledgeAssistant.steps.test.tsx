// @vitest-environment jsdom
/* The open-state and body assertions inspect details/closest/parentElement —
   jsdom hides nothing for a closed <details>, so the DOM shape IS the signal. */
/* eslint-disable testing-library/no-node-access */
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

// The labels this page renders for process rows (real values live in
// locales/*/common.json under ai.toolName* / ai.toolStep*).
const LABELS: Record<string, string> = {
  'ai.toolNameGrepCode': '搜索代码',
  'ai.toolNameReadFile': '读取文件',
  'ai.toolCalling.calling': '调用中…',
  'ai.toolStepArgs': '参数',
  'ai.toolStepResult': '结果',
  'ai.toolStepError': '出错',
}
const mockT = (key: string, opts?: { defaultValue?: string }) => LABELS[key] ?? opts?.defaultValue ?? key
vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: mockT }) }))

import { getConfig, listAllTags, askAIWithEvidenceStream } from '../../api/client'
import HomeKnowledgeAssistant, { isToolStepError, toolStepSummary } from './HomeKnowledgeAssistant'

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

// 2026-12-28: a tool round used to erase the body silently — the ask read as
// a pause with nothing happening. Now each call becomes a folded process row
// (DSH's 「执行了命令」shape) that survives into the settled answer.
describe('HomeKnowledgeAssistant tool process rows', () => {
  it('renders a folded row per tool call and expands to args + result', async () => {
    mockAsk.mockImplementation((_projectId, _question, _history, handlers) => {
      handlers.onDelta('让我先搜一下。')
      handlers.onToolCall(
        'c1',
        'grep_code',
        JSON.stringify({ repo_path: '/Users/jiangcheng/Workspace/Script/cinder', pattern: 'StartAskStream' }),
      )
      handlers.onToolResult(
        'c1',
        JSON.stringify({ matches: ['internal/service/wiki_evidence.go:1024: func (s *Service) StartAskStream'] }),
      )
      handlers.onDelta('找到了，入口在 wiki_evidence.go。')
      handlers.onDone({
        reply: '找到了，入口在 wiki_evidence.go。',
        evidence: { items: [], dropped: 0, elapsed_ms: 0, truncated: false },
        truncated: false,
      })
      return () => {}
    })

    await renderReady(
      <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={vi.fn()} />,
    )
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'StartAskStream 在哪' } })
    fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })

    // The row shows the tool's label and the one argument that matters.
    expect(await screen.findByText('搜索代码')).toBeTruthy()
    // The exact summary span (the user bubble also mentions StartAskStream).
    expect(screen.getByText('· StartAskStream')).toBeTruthy()
    // Collapsed by default. (jsdom does not hide a closed details' children,
    // so the assertion is on the open attribute, not on visibility.)
    const row = screen.getByText('· StartAskStream').closest('details')
    expect(row?.hasAttribute('open')).toBe(false)

    fireEvent.click(screen.getByText('搜索代码'))
    expect(row?.hasAttribute('open')).toBe(true)
    const argsBlock = screen.getByText('参数').parentElement
    expect(argsBlock?.textContent).toContain('StartAskStream')
    const resultBlock = screen.getByText('结果').parentElement
    expect(resultBlock?.textContent).toContain('wiki_evidence.go:1024')
    // The row survives into the settled answer, alongside it.
    expect(screen.getByText(/入口在 wiki_evidence\.go/)).toBeTruthy()
    expect(screen.getByText('搜索代码')).toBeTruthy()
  })

  it('marks a failed call with the error chip', async () => {
    mockAsk.mockImplementation((_projectId, _question, _history, handlers) => {
      handlers.onToolCall('c2', 'read_source_file', JSON.stringify({ repo_path: '/tmp/x', file_path: 'main.go' }))
      handlers.onToolResult('c2', JSON.stringify({ error: 'file not found' }))
      handlers.onDelta('文件读不到，我换个说法。')
      handlers.onDone({
        reply: '文件读不到，我换个说法。',
        evidence: { items: [], dropped: 0, elapsed_ms: 0, truncated: false },
        truncated: false,
      })
      return () => {}
    })

    await renderReady(
      <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={vi.fn()} />,
    )
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'q' } })
    fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })

    expect(await screen.findByText('出错')).toBeTruthy()
    expect(screen.getByText('读取文件')).toBeTruthy()
  })

  it('shows the calling chip while a call is still running', async () => {
    mockAsk.mockImplementation((_projectId, _question, _history, handlers) => {
      handlers.onToolCall('c3', 'search_notes', JSON.stringify({ query: '重试策略' }))
      // No result, no done: the ask is mid-tool.
      return () => {}
    })

    await renderReady(
      <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={vi.fn()} />,
    )
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'q' } })
    fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Enter' })

    expect(await screen.findByText('调用中…')).toBeTruthy()
  })
})

describe('toolStepSummary', () => {
  it('keeps slashes in patterns and queries instead of chopping to the last segment', () => {
    expect(
      toolStepSummary('grep_code', JSON.stringify({ repo_path: '/tmp/cinder', pattern: 'api/v1/.*' })),
    ).toBe('api/v1/.*')
    expect(
      toolStepSummary('search_notes', JSON.stringify({ query: 'CI/CD 流程' })),
    ).toBe('CI/CD 流程')
  })

  it('collapses a file path to its basename, including Windows separators', () => {
    expect(
      toolStepSummary('read_source_file', JSON.stringify({ repo_path: '/tmp/x', file_path: 'C:\\repo\\src\\main.go' })),
    ).toBe('main.go')
    expect(
      toolStepSummary('read_source_file', JSON.stringify({ repo_path: '/tmp/x', file_path: 'internal/service/aitools.go' })),
    ).toBe('aitools.go')
  })

  it('keeps a directory argument readable and prefers the meaningful key over repo_path', () => {
    expect(
      toolStepSummary('list_repo_files', JSON.stringify({ repo_path: '/tmp/x', dir: 'src/main/java' })),
    ).toBe('src/main/java')
    expect(
      toolStepSummary('query_daily_stats', JSON.stringify({ repo_path: '/Users/me/cinder', date: '2026-12-28' })),
    ).toBe('2026-12-28')
  })

  it('truncates long non-path values without chopping at slashes', () => {
    const long = 'a'.repeat(50)
    expect(toolStepSummary('grep_code', JSON.stringify({ pattern: long }))).toBe(`${'a'.repeat(41)}…`)
    expect(toolStepSummary('unknown_tool', '{bad json')).toBe('')
  })
})

describe('isToolStepError', () => {
  it('marks only backend error JSON with a message as failed', () => {
    expect(isToolStepError('{"error": "file not found"}')).toBe(true)
    expect(isToolStepError('{"error": ""}')).toBe(false)
    expect(isToolStepError('{"matches": ["internal/a.go:1: \\"error\\": 1"]}')).toBe(false)
    expect(isToolStepError('plain text result')).toBe(false)
  })
})
