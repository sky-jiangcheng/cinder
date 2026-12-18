// @vitest-environment jsdom
// SessionLogTimeline.test.tsx — the knowledge page's session timeline.
//
// What this pins (mirroring the handoff timeline's contract, plus the one
// thing that is specific to logs):
//   - entries group by day with 今天/昨天 headers;
//   - a card click opens the log's OWN read-only detail panel inline —
//     NOT a navigation to the notes detail page;
//   - the shared scope and query filters narrow the window client-side,
//     and the query also matches the source badge (codex / opencode / …);
//   - each card carries its source badge — which agent produced the
//     transcript is the one provenance bit a log card needs;
//   - the empty state speaks when no session logs exist;
//   - the load-more affordance appears once the fetched window is full.

import { describe, expect, it, vi, beforeEach, beforeAll } from 'vitest'
import { screen, render, fireEvent } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import i18n from '../i18n' // real i18next instance — assertions read user wording

vi.mock('../api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/client')>()
  return {
    ...actual,
    listSessionLogTimeline: vi.fn(),
    getNote: vi.fn(),
  }
})

import { listSessionLogTimeline, getNote, type SessionLogTimelineEntry, type Project, type Note } from '../api/client'
import SessionLogTimelineBody from './SessionLogTimeline'
import { getToday, getYesterday } from '../utils/dates'

const mockList = vi.mocked(listSessionLogTimeline)
const mockGetNote = vi.mocked(getNote)

const entry = (over: Partial<SessionLogTimelineEntry> = {}): SessionLogTimelineEntry => ({
  note_id: 1,
  project_id: 7,
  project_name: 'Cinder',
  source: 'codex',
  title: '给 BookStore 的 /signals 接口补一个前端 DTO · 019f7f28',
  excerpt: '给 BookStore 的 /signals 接口补一个前端 DTO。',
  created_at: `${getYesterday()} 09:00:00`,
  updated_at: `${getYesterday()} 09:00:00`,
  ...over,
})

const projects: Project[] = [
  { id: 7, name: 'Cinder' } as Project,
  { id: 9, name: 'Warden' } as Project,
]

const noop = () => {}

function renderBody(props: Partial<Parameters<typeof SessionLogTimelineBody>[0]> = {}) {
  return render(
    <MemoryRouter initialEntries={['/knowledge']}>
      <SessionLogTimelineBody
        scope={0}
        query=""
        projects={projects}
        onCount={noop}
        onError={noop}
        onLoading={noop}
        {...props}
      />
    </MemoryRouter>,
  )
}

beforeAll(async () => {
  await i18n.changeLanguage('zh-CN')
})

beforeEach(() => {
  vi.clearAllMocks()
})

describe('SessionLogTimelineBody', () => {
  it('groups entries by day with 今天/昨天 headers', async () => {
    mockList.mockResolvedValue([
      entry({ note_id: 1, updated_at: `${getYesterday()} 09:00:00`, title: '昨天的会话' }),
      entry({ note_id: 2, updated_at: `${getToday()} 18:40:11`, title: '今天的会话' }),
      entry({ note_id: 3, updated_at: `${getToday()} 10:00:00`, title: '今天更早的会话' }),
    ])
    renderBody()
    await screen.findByText('今天')
    expect(screen.getByText('昨天')).toBeTruthy()
    expect(screen.getAllByText('2 条').length).toBeGreaterThan(0)
    expect(screen.getByText('今天的会话')).toBeTruthy()
    expect(screen.getByText('昨天的会话')).toBeTruthy()
  })

  it("a card click opens the log's OWN detail panel, not the notes page", async () => {
    mockList.mockResolvedValue([entry({ note_id: 42 })])
    const fullNote: Partial<Note> = {
      id: 42,
      title: '给 BookStore 的 /signals 接口补一个前端 DTO · 019f7f28',
      content: '## 首次指令\n\n补一个前端 DTO。\n\n## 最近回复\n\n好的。',
    }
    mockGetNote.mockResolvedValue(fullNote as Note)
    renderBody()
    fireEvent.click(await screen.findByText('给 BookStore 的 /signals 接口补一个前端 DTO · 019f7f28'))
    await screen.findByText('补一个前端 DTO。')
    expect(mockGetNote).toHaveBeenCalledWith(42)
    const link = screen.getByRole('link', { name: '在笔记中打开' })
    expect(link.getAttribute('href')).toBe('/note/42')
  })

  it('clicking an open card collapses its detail', async () => {
    mockList.mockResolvedValue([entry({ note_id: 42 })])
    mockGetNote.mockResolvedValue({ id: 42, content: '正文' } as Note)
    renderBody()
    const card = await screen.findByText('给 BookStore 的 /signals 接口补一个前端 DTO · 019f7f28')
    fireEvent.click(card)
    await screen.findByText('正文')
    fireEvent.click(card)
    expect(screen.queryByText('在笔记中打开')).toBeNull()
  })

  it('the scope filter hides other projects', async () => {
    mockList.mockResolvedValue([
      entry({ note_id: 1, project_id: 7, project_name: 'Cinder', title: 'Cinder 的会话' }),
      entry({ note_id: 2, project_id: 9, project_name: 'Warden', title: 'Warden 的会话' }),
    ])
    renderBody({ scope: 9 })
    await screen.findByText('Warden 的会话')
    expect(screen.queryByText('Cinder 的会话')).toBeNull()
  })

  it('the query narrows by title, excerpt and source', async () => {
    mockList.mockResolvedValue([
      entry({ note_id: 1, title: '修滚动跟随', source: 'codebuddy' }),
      entry({ note_id: 2, title: '无关会话', excerpt: '提到了发版流水线', source: 'codex' }),
    ])
    renderBody({ query: 'codebuddy' })
    await screen.findByText('修滚动跟随')
    expect(screen.queryByText('无关会话')).toBeNull()
  })

  it('marks the source badge on every card', async () => {
    mockList.mockResolvedValue([entry({ source: 'opencode' })])
    renderBody()
    await screen.findByText('opencode')
  })

  it('the empty state speaks when there are no session logs', async () => {
    mockList.mockResolvedValue([])
    renderBody()
    await screen.findByText(/还没有会话日志/)
  })

  it('offers load-more once the fetched window is full', async () => {
    mockList.mockResolvedValue(Array.from({ length: 50 }, (_, i) => entry({ note_id: i + 1 })))
    renderBody()
    await screen.findByText('加载更早的会话')
    expect(screen.getByText('加载更早的会话')).toBeTruthy()
  })
})
