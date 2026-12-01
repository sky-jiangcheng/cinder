// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach } from 'vitest'

const callMock = vi.fn()
const isDesktopRuntimeMock = vi.fn(() => false)
vi.mock('./transport', () => ({
  call: (...args: unknown[]) => callMock(...args),
  isDesktopRuntime: () => isDesktopRuntimeMock(),
}))

import {
  askAIWithEvidence,
  captureClaudeHandoff,
  checkComponentUpdates,
  checkUpdate,
  exportMemoryPack,
  getCommitDiff,
  getCommitFile,
  importMemoryPack,
  searchCommits,
  fileAnswerAsPage,
  getAppVersion,
  getProjectDetail,
  getProjects,
  listAIModelsConfigured,
  openBrowserURL,
  recordAnswerFeedback,
  runComponentUpdate,
  searchAll,
  searchNotes,
  testAIChatConfigured,
  toggleStar,
} from './endpoints'
import type { Evidence } from './types'

beforeEach(() => {
  callMock.mockReset()
  callMock.mockResolvedValue([])
  isDesktopRuntimeMock.mockReset()
  isDesktopRuntimeMock.mockReturnValue(false)
})

describe('endpoint routing contract', () => {
  it('searchAll routes to the SearchAll binding and the /search path', async () => {
    await searchAll('登录 排查')
    expect(callMock).toHaveBeenCalledWith({
      method: 'SearchAll',
      args: ['登录 排查'],
      path: '/search?q=%E7%99%BB%E5%BD%95%20%E6%8E%92%E6%9F%A5',
    })
  })

  it('searchNotes routes to the SearchNotes binding', async () => {
    await searchNotes('fts query')
    expect(callMock).toHaveBeenCalledWith({
      method: 'SearchNotes',
      args: ['fts query'],
      path: '/notes/search?q=fts%20query',
    })
  })

  it('searchAll propagates a backend failure instead of degrading to []', async () => {
    callMock.mockRejectedValueOnce(new Error('fts index unavailable'))
    await expect(searchAll('q')).rejects.toThrow('fts index unavailable')
  })

  it('searchNotes propagates a backend failure instead of degrading to []', async () => {
    callMock.mockRejectedValueOnce(new Error('fts index unavailable'))
    await expect(searchNotes('q')).rejects.toThrow('fts index unavailable')
  })

  it('getProjects encodes date and starred params into the query string', async () => {
    await getProjects('2026-08-01', true)
    expect(callMock).toHaveBeenCalledWith({
      method: 'GetProjects',
      args: ['2026-08-01', true],
      path: '/projects?date=2026-08-01&starred=1',
    })
  })

  it('toggleStar POSTs to the star path and unwraps a bare boolean', async () => {
    callMock.mockResolvedValueOnce(true)
    const starred = await toggleStar(7)
    expect(callMock).toHaveBeenCalledWith({
      method: 'ToggleStar',
      args: [7],
      path: '/projects/7/star',
      init: { method: 'POST' },
    })
    expect(starred).toBe(true)
  })

  it('getProjectDetail routes to the detail path with the project id', async () => {
    callMock.mockResolvedValueOnce({ id: 3 })
    await getProjectDetail(3)
    expect(callMock).toHaveBeenCalledWith({
      method: 'GetProjectDetail',
      args: [3],
      path: '/projects/3',
    })
  })

  it('configured AI probes use saved-provider bindings without secret arguments', async () => {
    await listAIModelsConfigured()
    await testAIChatConfigured()
    expect(callMock).toHaveBeenNthCalledWith(1, { method: 'ListAIModelsConfigured' })
    expect(callMock).toHaveBeenNthCalledWith(2, { method: 'TestAIChatConfigured' })
  })

  it('captureClaudeHandoff POSTs per-project and returns the handoff result', async () => {
    const result = { note_id: 12, title: 'Session Handoff', tags: 'handoff, auto-captured' }
    callMock.mockResolvedValueOnce(result)
    const got = await captureClaudeHandoff(4)
    expect(callMock).toHaveBeenCalledWith({
      method: 'CaptureClaudeHandoff',
      args: [4],
      path: '/project/4/capture-claude-handoff',
      init: { method: 'POST' },
    })
    expect(got).toBe(result)
  })
})

const evidenceFixture: Evidence = {
  items: [{ ref: 'P1', type: 'page', id: 7, title: 'Payment Gateway retry policy', kind: 'entity', snippet: '...', rank: 1 }],
  dropped: 0,
  elapsed_ms: 3,
  truncated: false,
}

describe('evidence endpoints (ADR-0014 M6-W2)', () => {
  it('askAIWithEvidence routes to the AskAIWithEvidence binding', async () => {
    callMock.mockResolvedValue({ reply: 'because', evidence: evidenceFixture })
    const res = await askAIWithEvidence(12, 'why retries')
    expect(callMock).toHaveBeenCalledWith({ method: 'AskAIWithEvidence', args: [12, 'why retries'] })
    expect(res.reply).toBe('because')
    expect(res.evidence.items[0].ref).toBe('P1')
  })

  it('askAIWithEvidence degrades to an empty evidence set rather than null', async () => {
    // The panel dereferences evidence.items to decide what to show and what may be
    // filed; a null there is a blank tab and a dead button with no explanation.
    callMock.mockResolvedValue(null)
    const res = await askAIWithEvidence(12, 'why retries')
    expect(res.evidence.items).toEqual([])
  })

  it('fileAnswerAsPage forwards the retrieval the answer came from, plus its refs', async () => {
    callMock.mockResolvedValue(31)
    const id = await fileAnswerAsPage(12, 'why retries', 'Because [P1].', evidenceFixture, ['P1'])
    expect(callMock).toHaveBeenCalledWith({
      method: 'FileAnswerAsPage',
      args: [12, 'why retries', 'Because [P1].', evidenceFixture, ['P1']],
    })
    expect(id).toBe(31)
  })
})

describe('update endpoints', () => {
  it('openBrowserURL hands the URL to the OS browser in the desktop runtime', async () => {
    isDesktopRuntimeMock.mockReturnValue(true)
    await openBrowserURL('https://example.invalid/repotory-darwin-arm64.dmg')
    expect(callMock).toHaveBeenCalledWith({
      method: 'OpenBrowserURL',
      args: ['https://example.invalid/repotory-darwin-arm64.dmg'],
    })
  })

  it('openBrowserURL opens a new tab in a plain browser instead of calling a binding that cannot work there', async () => {
    // The headless server's own UI runs in a browser tab: the Wails binding has
    // no runtime context there, so the tab itself must do the opening.
    const openSpy = vi.spyOn(window, 'open').mockReturnValue(null)
    await openBrowserURL('https://example.invalid/release')
    expect(openSpy).toHaveBeenCalledWith('https://example.invalid/release', '_blank', 'noopener,noreferrer')
    expect(callMock).not.toHaveBeenCalled()
    openSpy.mockRestore()
  })

  it('checkUpdate routes to the CheckUpdate binding', async () => {
    const info = { current: '2.12.3', latest: '2.13.0', has_update: true }
    callMock.mockResolvedValueOnce(info)
    const got = await checkUpdate()
    expect(callMock).toHaveBeenCalledWith({ method: 'CheckUpdate', args: [] })
    expect(got).toBe(info)
  })

  it('searchCommits passes scope, term and paging through to the binding', async () => {
    const page = { items: [], total: 7, offset: 20, limit: 20 }
    callMock.mockResolvedValueOnce(page)
    expect(await searchCommits(137, 0, 'fix', 20, 20)).toBe(page)
    expect(callMock).toHaveBeenCalledWith({
      method: 'SearchCommits',
      args: [137, 0, 'fix', 20, 20],
    })
  })

  it('getCommitDiff and getCommitFile route to their bindings', async () => {
    callMock.mockResolvedValueOnce({ sha: 'abc1234', files: [] })
    await getCommitDiff(9, 'abc1234')
    expect(callMock).toHaveBeenCalledWith({ method: 'GetCommitDiff', args: [9, 'abc1234'] })

    callMock.mockResolvedValueOnce({ path: 'a.go', content: 'x', exists: true })
    await getCommitFile(9, 'abc1234', 'a.go', true)
    expect(callMock).toHaveBeenCalledWith({ method: 'GetCommitFile', args: [9, 'abc1234', 'a.go', true] })
  })

  it('checkComponentUpdates degrades to an empty list', async () => {
    callMock.mockResolvedValueOnce([{ id: 'mcp', installed: '2.40.1' }])
    expect(await checkComponentUpdates()).toEqual([{ id: 'mcp', installed: '2.40.1' }])
    expect(callMock).toHaveBeenCalledWith({ method: 'CheckComponentUpdates', args: [] })
    callMock.mockResolvedValueOnce(null)
    expect(await checkComponentUpdates()).toEqual([])
  })

  it('runComponentUpdate passes only the component id, never a command', async () => {
    const res = { command: 'brew upgrade --cask repotory-mcp', output: 'ok' }
    callMock.mockResolvedValueOnce(res)
    expect(await runComponentUpdate('mcp')).toBe(res)
    expect(callMock).toHaveBeenCalledWith({ method: 'RunComponentUpdate', args: ['mcp'] })
  })

  it('getAppVersion reads the version out of Health and degrades to empty', async () => {
    callMock.mockResolvedValueOnce({ status: 'ok', version: '2.12.3' })
    expect(await getAppVersion()).toBe('2.12.3')

    callMock.mockResolvedValueOnce({ status: 'error' })
    expect(await getAppVersion()).toBe('')

    callMock.mockRejectedValueOnce(new Error('backend down'))
    expect(await getAppVersion()).toBe('')
  })
})

describe('answer feedback endpoint', () => {
  it('sends the vote and evidence refs through the binding', async () => {
    await recordAnswerFeedback('问题', '答案', -1, ['page:12', 'note:7'])
    expect(callMock).toHaveBeenCalledWith({
      method: 'RecordAnswerFeedback',
      args: ['问题', '答案', -1, ['page:12', 'note:7']],
    })
  })
})

describe('memory pack endpoints', () => {
  it('exportMemoryPack routes to the binding without inventing arguments', async () => {
    const raw = '{"format":"cinder-memory-pack"}'
    callMock.mockResolvedValueOnce(raw)
    expect(await exportMemoryPack()).toBe(raw)
    expect(callMock).toHaveBeenCalledWith({ method: 'ExportMemoryPack' })
  })

  it('importMemoryPack forwards the chosen project and the exact file payload', async () => {
    const result = { synced: 3, updated: 0, skipped: 1 }
    callMock.mockResolvedValueOnce(result)
    const payload = '{"format":"cinder-memory-pack","schema":1}'
    expect(await importMemoryPack(42, payload)).toBe(result)
    expect(callMock).toHaveBeenCalledWith({
      method: 'ImportMemoryPack',
      args: [42, payload],
    })
  })
})
