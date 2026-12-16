// @vitest-environment jsdom
// CommandPalette.test.tsx — the ⌘K quick-switcher (ADR-0017 附录 4).
//
// What this pins:
//   - every row is ONE box. Hits and projects are <Link>, the two handoff
//     actions are <button>; `reset.css` has no button baseline, so a row that
//     skips the shared `cmdkItem` class renders as a native macOS pill — white
//     surface, content width, centred text — in the middle of a dark list. The
//     class is the invariant that keeps both tags on the same box;
//   - the list is grouped (快捷动作 / 笔记与待办 / 项目) instead of one
//     undifferentiated run of rows;
//
// The real i18n instance is used so the assertions read the wording a user
// reads, not translation keys.

import { describe, expect, it, vi, beforeEach } from 'vitest'
import { screen, render, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import i18n from '../i18n' // real i18next instance — otherwise t() returns raw keys

vi.mock('../api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/client')>()
  return {
    ...actual,
    getProjects: vi.fn(),
    searchAll: vi.fn(),
    captureClaudeHandoff: vi.fn(),
  }
})

import { getProjects, searchAll, type Project } from '../api/client'
import CommandPalette from './CommandPalette'

const mockProjects = vi.mocked(getProjects)
const mockSearchAll = vi.mocked(searchAll)

// Only three fields reach the palette (id for the link, name and repo_count for
// the row); the rest of Project is activity counters this component never reads,
// so the fixture stays short and casts once.
const project = (over: Partial<Project> = {}): Project =>
  ({ id: 7, name: 'CBiMoney', repo_count: 11, ...over }) as Project

// jsdom has no layout, so `scrollIntoView` is missing entirely — the palette's
// "keep the active row in view" effect calls it as soon as a list exists.
Element.prototype.scrollIntoView = () => {}

beforeEach(async () => {
  vi.clearAllMocks()
  await i18n.changeLanguage('zh-CN')
  mockProjects.mockResolvedValue([project(), project({ id: 8, name: 'CBiPay' })])
  mockSearchAll.mockResolvedValue([])
})

const renderPalette = () =>
  render(
    <MemoryRouter>
      <CommandPalette open onClose={() => {}} />
    </MemoryRouter>,
  )

describe('CommandPalette — 一行的盒子只有一个', () => {
  it('gives every row the shared row class, buttons included', async () => {
    renderPalette()

    // Two handoff actions + two projects on an idle palette.
    await waitFor(() => expect(screen.getAllByRole('option')).toHaveLength(4))

    for (const row of screen.getAllByRole('option')) {
      expect(row.className).toContain('cmdkItem')
    }
  })

  it('groups the rows instead of running them together', async () => {
    renderPalette()

    expect(await screen.findByText('快捷动作')).toBeTruthy()
    expect(await screen.findByText('项目')).toBeTruthy()
  })
})
