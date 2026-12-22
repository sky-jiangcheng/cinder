// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { screen, waitFor, fireEvent, render } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { lagged, renderReady, settle } from '../test/renderReady'

// Partial mock: override the backend-calling endpoints, keep everything else
// (getConnectionKind etc.) real so components like StatusBar keep working.
//
// Home is the console now (ADR-0038 decision 2): it loads the project list for
// the scope selector and the hot-project recommendation, and the console asks
// the backend for the config and the tag list.
vi.mock('../api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/client')>()
  const searchAllMock = vi.fn()
  return {
    ...actual,
    getProjects: vi.fn(),
    getConfig: vi.fn(),
    listAllTags: vi.fn(),
    searchAll: searchAllMock,
    // ADR-0077: the pages search progressively now — local hits first, then a
    // poll for the semantic ones. The runner is faked on top of the searchAll
    // mock, so a test states its hits once and every search path sees them.
    runProgressiveSearch: vi.fn((q: string, h: { onUpdate: (j: unknown) => void }) => {
      void searchAllMock(q).then((hits: unknown[]) => h.onUpdate({ id: 'job', query: q, state: 'done', hits: hits as never[] }))
      return { cancel: () => {} }
    }),
    listRecentHandoffs: vi.fn(),
    getSummary: vi.fn(),
    getTodoCounts: vi.fn(),
    getNoteCounts: vi.fn(),
    getHeatmapData: vi.fn(),
    getStatusBar: vi.fn(),
    getScanStatus: vi.fn(),
  }
})

// Same stable-t convention as useKnowledgePage.test.tsx: components pass
// defaultValue inline, so the mock returns it verbatim.
const mockT = (_key: string, opts?: { defaultValue?: string }) => opts?.defaultValue ?? _key

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: mockT }),
}))

import {
  getProjects,
  getConfig,
  listAllTags,
  searchAll,
  type Project,
} from '../api/client'
import Home from './Home'
import { loadDialogue, type DialogueMessage } from './home/HomeKnowledgeAssistant'

const mockGetProjects = vi.mocked(getProjects)
const mockGetConfig = vi.mocked(getConfig)
const mockListAllTags = vi.mocked(listAllTags)
const mockSearch = vi.mocked(searchAll)

const project = (over: Partial<Project> = {}): Project => ({
  id: 7,
  name: 'Alpha',
  root_path: '/x',
  level_override: 0,
  is_auto_grouped: false,
  is_starred: false,
  created_at: '',
  repo_count: 1,
  total_added: 0,
  total_deleted: 0,
  my_added: 0,
  my_deleted: 0,
  my_files: 0,
  my_added_7d: 0,
  is_workday: false,
  below_standard: false,
  ...over,
})


const renderHome = async () => { await renderReady(<Home />) }

const flush = async () => { await waitFor(() => {}) }

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.removeItem('repotory.home.scope.v1')
  mockGetProjects.mockResolvedValue([])
  mockGetConfig.mockResolvedValue({ config: {}, scan_roots: [] })
  mockListAllTags.mockResolvedValue([])
  mockSearch.mockResolvedValue([])
})

describe('Home console (ADR-0038 decision 2)', () => {
  it('opens on the idle state: one question box plus the merged recommendation area', async () => {
    mockListAllTags.mockResolvedValue(['网关', '鉴权'])
    mockGetProjects.mockResolvedValue([project({ name: 'Alpha' })])
    await renderHome()

    // One textbox — the console has a single input, not a search box next to
    // a chat box.
    expect(screen.getAllByRole('textbox')).toHaveLength(1)
    // The three recommendation sources live in one place.
    expect(screen.getByText('从这些开始')).toBeTruthy()
    expect(screen.getByText('快捷提问')).toBeTruthy()
    expect(screen.getByText('热门项目')).toBeTruthy()
    expect(screen.getByText('热门标签')).toBeTruthy()
    expect(await screen.findByText('#网关')).toBeTruthy()
  })

  it('keeps the numbers off the home screen — the dashboard is the only authority', async () => {
    await renderHome()
    await flush()
    // The project quick cards and the today card moved to the dashboard
    // (ADR-0038 decision 5): two screens must not answer "how much today"
    // with two different numbers.
    expect(screen.queryByText('重点项目速览')).toBeNull()
    expect(screen.queryByText('今日开发动态')).toBeNull()
    expect(screen.queryByRole('link', { name: /进入完整仪表盘/ })).toBeNull()
  })

  // ADR-0026 promotion criterion 2. The knowledge-scope selector has the
  // exact shape that used to flake in Review — a static option keeps the
  // <select> mounted on the first render while the project options land later —
  // and until this test nothing in the suite had ever touched it. Written after
  // the floor existed, it waits for the option rather than the combobox, so it
  // also holds with REPO_TEST_LAG_MS set; the await-the-combobox pattern it
  // replaces could not.
  it('offers late-arriving projects in the knowledge scope selector', async () => {
    mockGetProjects.mockImplementation(() => lagged([project()]))
    await renderHome()
    // Wait for the option — it is the data — and only then take the select by
    // role, so this file needs no DOM traversal at all (ADR-0026 条件 4).
    await screen.findByRole('option', { name: 'Alpha' })
    const select = (await screen.findByRole('combobox', {
      name: '检索范围',
    })) as HTMLSelectElement
    fireEvent.change(select, { target: { value: '7' } })
    await waitFor(() => expect(select.value).toBe('7'))
  })

  it('restores the last chosen scope on remount instead of snapping to whole-library', async () => {
    // ADR-0026: the console is a lazy route, so this is exactly the remount
    // that used to reset the selector to 0 every time. The remembered choice
    // must survive it — that is the whole point of narrowing the default.
    localStorage.setItem('repotory.home.scope.v1', '7')
    mockGetProjects.mockResolvedValue([project()])
    await renderHome()
    await screen.findByRole('option', { name: 'Alpha' })
    const select = (await screen.findByRole('combobox', { name: '检索范围' })) as HTMLSelectElement
    expect(select.value).toBe('7')
  })
})

// 检索只有一个入口：知识库页。首页曾经也能搜——同一个输入框配一个「问答/搜索」
// 开关，命中列表画进对话流。两个入口的结果集不一样（首页按项目名补匹配，知识库
// 走跨项目检索），留两个就是让人挑一个信。这一组用例钉住「首页不再有第二个搜索
// 入口」，以及旧链接仍然把词送到知识库，而不是静默变成一个空白首页。
describe('Home console — 检索只在知识库 (ADR-0084)', () => {
  // 只挂一个静态占位页：要验证的是「有没有走到 /knowledge、带没带 q」，
  // 渲染真的 Knowledge 页会把这条断言埋进它自己的加载态里。
  const renderRoute = async (entry: string) => {
    const result = render(
      <MemoryRouter initialEntries={[entry]}>
        <Routes>
          <Route path="/" element={<Home />} />
          <Route path="/knowledge" element={<div>KNOWLEDGE PAGE</div>} />
        </Routes>
      </MemoryRouter>,
    )
    await settle()
    return result
  }

  it('has no search mode left: one box, and no 问答/搜索 toggle', async () => {
    await renderHome()
    expect(screen.queryByRole('button', { name: '搜索' })).toBeNull()
    expect(screen.queryByRole('button', { name: '问答' })).toBeNull()
    // Still exactly one input: this console asks, it does not search.
    expect(screen.getAllByRole('textbox')).toHaveLength(1)
  })

  it('hands a ?q= deep link to the knowledge page instead of searching here', async () => {
    await renderRoute('/?q=%E7%99%BB%E5%BD%95')
    expect(await screen.findByText('KNOWLEDGE PAGE')).toBeTruthy()
    // The word travels in the URL; nothing is retrieved on the way.
    expect(mockSearch).not.toHaveBeenCalled()
  })

  it('sends a hot tag to the knowledge search rather than running one here', async () => {
    mockListAllTags.mockResolvedValue(['网关'])
    await renderRoute('/')
    fireEvent.click(await screen.findByText('#网关'))
    expect(await screen.findByText('KNOWLEDGE PAGE')).toBeTruthy()
    expect(mockSearch).not.toHaveBeenCalled()
  })

  // 旧版本把命中列表存进过历史。首页已经不画它，留着只会渲染成一串空回答。
  it('drops search messages saved by an older build when loading history', () => {
    const legacy = [
      { id: 'a', role: 'user', content: '登录', timestamp: '10:00' },
      { id: 'b', role: 'assistant', content: '', timestamp: '10:00', kind: 'search' },
      { id: 'c', role: 'assistant', content: '答案', timestamp: '10:01' },
    ] satisfies DialogueMessage[]
    localStorage.setItem('repotory.home.dialogue.v1', JSON.stringify(legacy))
    expect(loadDialogue().map(m => m.id)).toEqual(['a', 'c'])
    localStorage.removeItem('repotory.home.dialogue.v1')
  })
})
