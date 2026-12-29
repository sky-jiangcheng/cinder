// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach, beforeAll } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import i18n from '../i18n'

vi.mock('../api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/client')>()
  return {
    ...actual,
    getConfig: vi.fn().mockResolvedValue({ config: {}, scan_roots: [] }),
    reviewNotifyCount: vi.fn().mockResolvedValue(0),
  }
})

// The tab bodies own their own data fetching and are covered by their own
// tests; this suite pins the Settings information architecture only.
vi.mock('./settings/ScanRootsTab', () => ({ default: () => <div>scan-body</div> }))
vi.mock('./settings/StandardsTab', () => ({ default: () => <div>standards-body</div> }))
vi.mock('./settings/AuthorsTab', () => ({ default: () => <div>authors-body</div> }))
vi.mock('./settings/AppearanceTab', () => ({ default: () => <div>appearance-body</div> }))
vi.mock('./settings/PluginsTab', () => ({ default: () => <div>plugins-body</div> }))
vi.mock('./settings/AiTab', () => ({ default: () => <div>ai-body</div> }))
vi.mock('./settings/ReviewTab', () => ({ default: () => <div>review-body</div> }))
vi.mock('./settings/ActionsTab', () => ({ default: () => <div>actions-body</div> }))
vi.mock('./settings/UpdatesTab', () => ({ default: () => <div>updates-body</div> }))

import Settings from './Settings'

const renderSettings = (url = '/settings') =>
  render(
    <MemoryRouter initialEntries={[url]}>
      <Settings />
    </MemoryRouter>,
  )

beforeAll(async () => {
  await i18n.changeLanguage('zh-CN')
})

beforeEach(() => {
  vi.clearAllMocks()
})

describe('Settings — consolidated section list', () => {
  it('shows eight uniformly named sections with no dangling Code Review link', async () => {
    renderSettings()
    const tabs = await screen.findAllByRole('tab')
    expect(tabs.map(t => t.textContent)).toEqual([
      '仓库与统计', '外观与语言', '记忆与集成', '技能包', '模型与检索', '自动审查', '维护操作', '版本更新',
    ])
    expect(screen.queryByRole('link', { name: '代码审查' })).toBeNull()
    // The three short git-config pages live together in the merged section.
    expect(screen.getByText('scan-body')).toBeTruthy()
    expect(screen.getByText('standards-body')).toBeTruthy()
    expect(screen.getByText('authors-body')).toBeTruthy()
  })

  it('hosts Code Review as a link inside Automated review', async () => {
    renderSettings('/settings?tab=review')
    expect(await screen.findByText('review-body')).toBeTruthy()
    expect(screen.getByRole('link', { name: /打开代码审查报告/ }).getAttribute('href')).toBe('/code-review')
  })

  it('maps legacy deep links onto the merged sections', async () => {
    renderSettings('/settings?tab=standards')
    expect(await screen.findByText('standards-body')).toBeTruthy()
    expect(screen.getByRole('tab', { name: '仓库与统计' }).getAttribute('aria-selected')).toBe('true')
  })
})
