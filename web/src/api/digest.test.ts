// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('./client', () => ({
  browseWikiPages: vi.fn(),
  latestReviewReport: vi.fn(),
  listHandoffTimeline: vi.fn(),
}))

import { browseWikiPages, latestReviewReport, listHandoffTimeline } from './client'
import {
  DIGEST_SOURCES,
  digestWeekStart,
  isDigestUnread,
  loadDigest,
  onDigestChange,
  readDigestConfig,
  writeDigestConfig,
} from './digest'

const mockPages = vi.mocked(browseWikiPages)
const mockReport = vi.mocked(latestReviewReport)
const mockHandoffs = vi.mocked(listHandoffTimeline)

beforeEach(() => {
  localStorage.clear()
  mockPages.mockReset().mockResolvedValue([])
  mockReport.mockReset().mockResolvedValue({ findings: [] })
  mockHandoffs.mockReset().mockResolvedValue([])
})

describe('digest week boundary', () => {
  it('puts Sunday in the week that started on Monday', () => {
    expect(digestWeekStart(new Date(2026, 10, 29, 23, 59))).toBe('2026-11-23')
    expect(digestWeekStart(new Date(2026, 10, 30, 0, 1))).toBe('2026-11-30')
  })
})

describe('digest preference', () => {
  it('defaults to off with every source selected', () => {
    expect(readDigestConfig()).toEqual({ enabled: false, sources: DIGEST_SOURCES, seen: '' })
  })

  it('round-trips and notifies listeners', () => {
    const listener = vi.fn()
    const off = onDigestChange(listener)
    writeDigestConfig({ enabled: true, sources: ['adr'], seen: '2026-11-23' })
    expect(readDigestConfig()).toEqual({ enabled: true, sources: ['adr'], seen: '2026-11-23' })
    expect(listener).toHaveBeenCalledTimes(1)
    off()
  })

  it('ignores a corrupt stored value', () => {
    localStorage.setItem('repotory:digest', 'not json')
    expect(readDigestConfig().enabled).toBe(false)
  })
})

describe('digest aggregation', () => {
  it('keeps only this week\'s handoffs and ADRs, and unreviewed high findings', async () => {
    const since = digestWeekStart()
    mockHandoffs.mockResolvedValue([
      { note_id: 1, project_id: 1, project_name: 'Alpha', title: 'This handoff', excerpt: '', created_at: since, updated_at: `${since} 10:00:00`, auto_captured: false },
      { note_id: 2, project_id: 1, project_name: 'Alpha', title: 'Old handoff', excerpt: '', created_at: '2020-01-01', updated_at: '2020-01-01 10:00:00', auto_captured: false },
    ])
    mockPages.mockResolvedValue([
      { id: 9, slug: 'adr-0042', title: 'ADR-0042: decided', kind: 'synthesis', project_id: 0, updated_at: `${since} 11:00:00`, snippet: '' },
      { id: 10, slug: 'concept', title: 'Ordinary concept', kind: 'concept', project_id: 0, updated_at: `${since} 11:00:00`, snippet: '' },
    ] as Awaited<ReturnType<typeof browseWikiPages>>)
    mockReport.mockResolvedValue({
      findings: [
        { id: 3, run_id: 1, repo_path: '/r', file_path: 'a.go', line: 1, rule: 'r', severity: 'high', verdict: 'confirmed', message: 'real risk' },
        { id: 4, run_id: 1, repo_path: '/r', file_path: 'b.go', line: 2, rule: 'r', severity: 'low', verdict: 'confirmed', message: 'minor' },
        { id: 5, run_id: 1, repo_path: '/r', file_path: 'c.go', line: 3, rule: 'r', severity: 'high', verdict: 'dismissed', message: 'rejected' },
      ],
    })

    const d = await loadDigest()
    expect(d.items.handoff.map(x => x.title)).toEqual(['This handoff'])
    expect(d.items.adr.map(x => x.key)).toEqual(['wiki:9'])
    expect(d.items.alert.map(x => x.title)).toEqual(['real risk'])
  })

  it('degrades a failing feed to an empty section', async () => {
    mockHandoffs.mockRejectedValue(new Error('rpc down'))
    const d = await loadDigest()
    expect(d.items.handoff).toEqual([])
  })

  it('is unread only when enabled, unseen and the selected feeds have items', async () => {
    const d = await loadDigest()
    const cfg = { enabled: true, sources: ['handoff'] as const, seen: '' }
    expect(isDigestUnread({ ...cfg, sources: [...cfg.sources] }, d)).toBe(false)
    mockHandoffs.mockResolvedValue([
      { note_id: 1, project_id: 1, project_name: 'A', title: 't', excerpt: '', created_at: '', updated_at: `${d.weekStart} 10:00:00`, auto_captured: false },
    ])
    const filled = await loadDigest()
    expect(isDigestUnread({ ...cfg, sources: [...cfg.sources] }, filled)).toBe(true)
    expect(isDigestUnread({ ...cfg, sources: [...cfg.sources], seen: d.weekStart }, filled)).toBe(false)
    expect(isDigestUnread({ ...cfg, enabled: false, sources: [...cfg.sources] }, filled)).toBe(false)
  })
})
