// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'

vi.mock('react-i18next', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react-i18next')>()
  return { ...actual, useTranslation: () => ({ t: (key: string) => key }) }
})

vi.mock('../api/digest', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/digest')>()
  return {
    ...actual,
    loadDigest: vi.fn(),
    readDigestConfig: vi.fn(),
    writeDigestConfig: vi.fn(),
    onDigestChange: vi.fn(() => () => {}),
  }
})

import { loadDigest, readDigestConfig, writeDigestConfig } from '../api/digest'
import WeeklyDigest from './WeeklyDigest'

const mockLoad = vi.mocked(loadDigest)
const mockRead = vi.mocked(readDigestConfig)
const mockWrite = vi.mocked(writeDigestConfig)

const digest = {
  weekStart: '2026-11-23',
  items: {
    handoff: [{ key: 'note:1', title: 'Sprint handoff', detail: 'Alpha', to: '/note/1' }],
    adr: [{ key: 'wiki:9', title: 'ADR-0042', detail: 'adr-0042', to: '/wiki/9' }],
    alert: [{ key: 'finding:3', title: 'risk', detail: 'a.go', to: '/code-review' }],
  },
}

beforeEach(() => {
  mockRead.mockReset().mockReturnValue({ enabled: false, sources: ['handoff', 'adr', 'alert'], seen: '' })
  mockLoad.mockReset().mockResolvedValue(digest)
  mockWrite.mockReset()
})

describe('weekly digest card', () => {
  it('shows only the subscribe switch until the user opts in', async () => {
    render(<MemoryRouter><WeeklyDigest /></MemoryRouter>)
    expect(await screen.findByRole('checkbox', { name: 'digest.enable' })).toBeTruthy()
    expect(screen.queryByText('digest.source.handoff')).toBeNull()
    expect(screen.queryByRole('link', { name: 'Sprint handoff' })).toBeNull()
  })

  it('persists the opt-in and renders every selected feed as links', async () => {
    render(<MemoryRouter><WeeklyDigest /></MemoryRouter>)
    fireEvent.click(screen.getByRole('checkbox', { name: 'digest.enable' }))

    expect(mockWrite).toHaveBeenCalledWith({
      enabled: true, sources: ['handoff', 'adr', 'alert'], seen: '',
    })
    expect(await screen.findByRole('link', { name: 'Sprint handoff' })).toBeTruthy()
    expect(screen.getByRole('link', { name: 'ADR-0042' }).getAttribute('href')).toBe('/wiki/9')
    expect(screen.getByRole('link', { name: 'risk' }).getAttribute('href')).toBe('/code-review')
    expect(screen.getByRole('button', { name: 'digest.markRead' })).toBeTruthy()
  })

  it('acknowledges the current week and stops nagging', async () => {
    render(<MemoryRouter><WeeklyDigest /></MemoryRouter>)
    fireEvent.click(screen.getByRole('checkbox', { name: 'digest.enable' }))
    fireEvent.click(await screen.findByRole('button', { name: 'digest.markRead' }))
    expect(mockWrite).toHaveBeenLastCalledWith({
      enabled: true, sources: ['handoff', 'adr', 'alert'], seen: '2026-11-23',
    })
  })

  it('drops a source from the digest without hiding the other feeds', async () => {
    mockRead.mockReturnValue({ enabled: true, sources: ['handoff', 'adr', 'alert'], seen: '' })
    render(<MemoryRouter><WeeklyDigest /></MemoryRouter>)
    fireEvent.click(await screen.findByRole('checkbox', { name: 'digest.source.adr' }))
    expect(mockWrite).toHaveBeenCalledWith({
      enabled: true, sources: ['handoff', 'alert'], seen: '',
    })
    expect(screen.queryByRole('link', { name: 'ADR-0042' })).toBeNull()
    expect(screen.getByRole('link', { name: 'Sprint handoff' })).toBeTruthy()
  })
})
