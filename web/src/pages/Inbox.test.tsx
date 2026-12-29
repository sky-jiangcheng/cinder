// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach, beforeAll } from 'vitest'
import { fireEvent, screen, waitFor } from '@testing-library/react'
import i18n from '../i18n'
import { renderReady } from '../test/renderReady'

vi.mock('../api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/client')>()
  return {
    ...actual,
    getTodoCounts: vi.fn(),
    getProjects: vi.fn(),
    listTodos: vi.fn(),
    createTodo: vi.fn(),
    toggleTodo: vi.fn(),
    deleteTodo: vi.fn(),
    reorderTodos: vi.fn(),
    listPendingWikiPages: vi.fn(),
    approveWikiPage: vi.fn(),
    rejectWikiPage: vi.fn(),
    findMergeCandidates: vi.fn(),
    mergeWikiPages: vi.fn(),
    listCompileJobs: vi.fn(),
    cancelCompileJob: vi.fn(),
    startCompileJob: vi.fn(),
    startLintJob: vi.fn(),
    latestReviewReport: vi.fn(),
  }
})

vi.mock('react-i18next', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react-i18next')>()
  return { ...actual, useTranslation: () => ({ t: (key: string) => key }) }
})

vi.mock('../components/WeeklyDigest', () => ({
  default: () => null,
}))

import {
  getTodoCounts, getProjects, listTodos, toggleTodo,
  listPendingWikiPages, approveWikiPage, findMergeCandidates,
  listCompileJobs, latestReviewReport,
  type WikiPendingPage,
} from '../api/client'
import Inbox from './Inbox'

const renderInbox = (route = '/inbox') =>
  renderReady(<Inbox />, { initialEntries: [route] })

beforeAll(() => { i18n.changeLanguage('zh-CN') })
beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(getTodoCounts).mockResolvedValue([{ project_id: 3, count: 1, total: 1 }])
  vi.mocked(getProjects).mockResolvedValue([{ id: 3, name: 'CBiMoney' } as never])
  vi.mocked(listTodos).mockResolvedValue([
    { id: 7, project_id: 3, title: '修一下 CI', completed: false, priority: 0, sort_order: 0,
      created_at: '', updated_at: '' },
  ])
  vi.mocked(toggleTodo).mockResolvedValue(undefined)
  vi.mocked(listPendingWikiPages).mockResolvedValue([])
  vi.mocked(approveWikiPage).mockResolvedValue(undefined)
  vi.mocked(findMergeCandidates).mockResolvedValue({ candidates: [] } as never)
  vi.mocked(listCompileJobs).mockResolvedValue([])
  vi.mocked(latestReviewReport).mockResolvedValue({ findings: [] } as never)
})

describe('Inbox — settings-style two-column action surface (ADR-0091)', () => {
  it('shows five in-place tabs and works todos without linking to project detail', async () => {
    renderInbox()
    const tabs = await screen.findAllByRole('tab')
    expect(tabs.map(x => x.textContent)).toEqual([
      'inbox.todosTab1', 'inbox.reviewTab0', 'inbox.mergeTab0', 'inbox.jobsTab0', 'inbox.codeTab0',
    ])
    expect(await screen.findByText('修一下 CI')).toBeTruthy()
    expect(screen.queryByRole('link', { name: /CBiMoney/ })).toBeNull()
    expect(screen.getByPlaceholderText('todo.addPlaceholder')).toBeTruthy()
    fireEvent.click(screen.getByRole('checkbox'))
    await waitFor(() => expect(toggleTodo).toHaveBeenCalledWith(7))
  })

  it('collects the approval queue into the Review tab', async () => {
    vi.mocked(listPendingWikiPages).mockResolvedValue([{
      page: { id: 11, project_id: 3, title: '待审知识页', slug: 's', content: '', status: 'pending',
        created_at: '', updated_at: '' },
    } as unknown as WikiPendingPage])
    renderInbox()
    fireEvent.click(await screen.findByRole('tab', { name: /inbox.reviewTab/ }))
    expect(await screen.findByText('待审知识页')).toBeTruthy()
    fireEvent.click(screen.getByText('inbox.approve'))
    await waitFor(() => expect(approveWikiPage).toHaveBeenCalledWith(11))
  })

  it('keeps merge suggestions and failed jobs as in-place tabs with full-workflow links', async () => {
    vi.mocked(findMergeCandidates).mockResolvedValue({
      candidates: [{ loser_id: 1, loser_slug: 'old', winner_id: 2, winner_slug: 'new',
        score: 0.9, signals: ['title-overlap'], shared_notes: 2, project_id: 3 }],
    } as never)
    vi.mocked(listCompileJobs).mockResolvedValue([
      { id: 9, project_id: 3, status: 'failed', kind: 'compile', error: 'interrupted_by_restart',
        notes_total: 8, notes_done: 2 } as never,
    ])
    renderInbox()
    fireEvent.click(await screen.findByRole('tab', { name: /inbox.mergeTab/ }))
    expect(await screen.findByText('old')).toBeTruthy()
    expect(screen.getByRole('link', { name: 'inbox.mergeOpenFull' }).getAttribute('href')).toBe('/review?view=merge')

    fireEvent.click(screen.getByRole('tab', { name: /inbox.jobsTab/ }))
    expect(await screen.findByText('review.error')).toBeTruthy()
    expect(screen.getByText('review.retryJob')).toBeTruthy()
    expect(screen.getByRole('link', { name: 'inbox.jobsOpenFull' }).getAttribute('href')).toBe('/review?view=jobs')
  })

  it('renders code review findings grouped by file in the code tab', async () => {
    vi.mocked(latestReviewReport).mockResolvedValue({
      findings: [{ id: 5, repo_path: '/repo', file_path: 'a.go', line: 12, rule: 'nil-deref',
        severity: 'high', verdict: 'unverified' }],
    } as never)
    renderInbox()
    fireEvent.click(await screen.findByRole('tab', { name: /inbox.codeTab/ }))
    expect(await screen.findByText('a.go')).toBeTruthy()
    expect(screen.getByText('nil-deref')).toBeTruthy()
    expect(screen.getByRole('link', { name: 'inbox.codeOpenFull' }).getAttribute('href')).toBe('/code-review')
  })

  it('says the counts are not reliable when a queue cannot be read', async () => {
    vi.mocked(listPendingWikiPages).mockRejectedValue(new Error('boom'))
    renderInbox()
    expect(await screen.findByText('inbox.unreadable')).toBeTruthy()
  })
})
