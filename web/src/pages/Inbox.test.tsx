// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { fireEvent, screen } from '@testing-library/react'
import { renderReady } from '../test/renderReady'

// Partial mock: only the five queues the inbox counts. The digest card is
// mocked out too — it owns a separate workflow and would need its own storage
// setup for no benefit to a destination test.
vi.mock('../api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/client')>()
  return {
    ...actual,
    getTodoCounts: vi.fn(),
    getProjects: vi.fn(),
    listPendingWikiPages: vi.fn(),
    findMergeCandidates: vi.fn(),
    listCompileJobs: vi.fn(),
    latestReviewReport: vi.fn(),
  }
})

// The labels come back as their own keys, so the assertions read as
// "this count goes there" rather than as translation assertions.
vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, opts?: { defaultValue?: string }) => opts?.defaultValue ?? key,
  }),
}))

vi.mock('../components/WeeklyDigest', () => ({ default: () => null }))

import {
  findMergeCandidates, getProjects, getTodoCounts, latestReviewReport, listCompileJobs,
  listPendingWikiPages, type MergeCandidateReport, type Project, type ReviewSnapshot,
} from '../api/client'
import Inbox from './Inbox'

const mockTodos = vi.mocked(getTodoCounts)
const mockProjects = vi.mocked(getProjects)
const mockPending = vi.mocked(listPendingWikiPages)
const mockMerge = vi.mocked(findMergeCandidates)
const mockJobs = vi.mocked(listCompileJobs)
const mockReport = vi.mocked(latestReviewReport)

// The review page is one route with five queues: the ?view= parameter is the
// only thing that distinguishes them. A bare "/review" means "pending", so
// these hrefs are the contract this test protects.
const DESTINATIONS: Array<[string, string]> = [
  ['pending', '/review'],
  ['merge', '/review?view=merge'],
  ['jobs', '/review?view=jobs'],
  ['code', '/code-review'],
]

// A row link's accessible name is its label followed by the count ("pending 0").
// Matching on that name — rather than on a DOM ancestor — is what keeps the
// assertion honest about WHICH count links WHERE, and it stays clear of direct
// node access. The pattern is anchored so a future nav link such as "Code
// review" cannot satisfy the "code" row.
const linkNamed = (label: string) => new RegExp(`^${label}\\s*\\d*$`)

describe('Inbox — a count links to the queue it counts', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockTodos.mockResolvedValue([
      { project_id: 4, count: 2, total: 2 },
      { project_id: 9, count: 1, total: 1 },
    ])
    mockProjects.mockResolvedValue([
      { id: 4, name: 'Alpha' },
      { id: 9, name: 'Beta' },
    ] as Project[])
    mockPending.mockResolvedValue([])
    mockMerge.mockResolvedValue({ candidates: [] } as unknown as MergeCandidateReport)
    mockJobs.mockResolvedValue([])
    mockReport.mockResolvedValue({ findings: [] } as unknown as ReviewSnapshot)
  })

  it('deep-links merge suggestions and failed jobs past the pending tab', async () => {
    await renderReady(<Inbox />)
    for (const [label, href] of DESTINATIONS) {
      const link = await screen.findByRole('link', { name: linkNamed(label) })
      expect(link.getAttribute('href')).toBe(href)
    }
  })

  it('expands todos into one link per project, not a dashboard detour', async () => {
    await renderReady(<Inbox />)
    const toggle = await screen.findByRole('button', { name: /todos/ })
    // No global todo route exists: a jump here would land on an unrelated
    // landing page. The row has to open the projects that own the todos.
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    fireEvent.click(toggle)
    expect(toggle.getAttribute('aria-expanded')).toBe('true')
    // Each project line is a link to that project's todos tab; the project
    // name is the link's accessible-name prefix, the count follows it.
    const alpha = await screen.findByRole('link', { name: linkNamed('Alpha') })
    const beta = await screen.findByRole('link', { name: linkNamed('Beta') })
    expect(alpha.getAttribute('href')).toBe('/project/4?tab=todos')
    expect(beta.getAttribute('href')).toBe('/project/9?tab=todos')
  })

  it('says the counts are not reliable when a queue cannot be read', async () => {
    mockPending.mockRejectedValueOnce(new Error('binding unavailable'))
    await renderReady(<Inbox />)
    // The page exists to answer "what needs a decision", and "nothing" is the
    // one wrong answer it can give. A dead binding still renders its row, but
    // the page has to say the number is a guess rather than present the zero.
    expect(await screen.findByText(/读取失败/)).toBeTruthy()
    expect(screen.getByRole('link', { name: linkNamed('pending') })).toBeTruthy()
  })
})
