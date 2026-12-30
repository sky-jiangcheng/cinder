// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import FirstRunGuide, { ONBOARD_DONE_KEY, ONBOARD_SCENARIO_KEY, openFirstRunGuide } from './FirstRunGuide'

vi.mock('react-i18next', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react-i18next')>()
  return {
    ...actual,
    useTranslation: () => ({
      t: (key: string, opts?: { current?: number }) =>
        key === 'onboarding.progress' ? `Step ${opts?.current} of 3` : key,
    }),
  }
})

vi.mock('../api/client', () => ({ getConfig: vi.fn() }))

import { getConfig } from '../api/client'

const mockGetConfig = vi.mocked(getConfig)

const renderGuide = () => render(<MemoryRouter><FirstRunGuide /></MemoryRouter>)

beforeEach(() => {
  localStorage.clear()
  mockGetConfig.mockReset().mockResolvedValue({
    config: { ai_chat_base_url: 'https://ai.example/v1', ai_chat_model: 'test-model' },
    scan_roots: [],
  })
})

describe('first-run guide', () => {
  it('does not open on launch; only after the manual reopen event', () => {
    renderGuide()
    expect(screen.queryByRole('dialog')).toBeNull()
    act(() => openFirstRunGuide())
    expect(screen.getByRole('dialog')).toBeTruthy()
  })

  it('walks all three steps, stores the scenario and orders the first action', async () => {
    renderGuide()
    act(() => openFirstRunGuide())
    expect(screen.getByRole('dialog')).toBeTruthy()
    expect((screen.getByRole('button', { name: 'onboarding.next' }) as HTMLButtonElement).disabled).toBe(true)

    fireEvent.click(screen.getByRole('button', { name: /onboarding.scenario.code/ }))
    fireEvent.click(screen.getByRole('button', { name: 'onboarding.next' }))

    expect(screen.getByText('onboarding.aiTitle')).toBeTruthy()
    expect(await screen.findByText('onboarding.aiReady')).toBeTruthy()
    expect(mockGetConfig).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: 'onboarding.next' }))
    expect(screen.getByText('onboarding.startTitle')).toBeTruthy()
    expect(localStorage.getItem(ONBOARD_SCENARIO_KEY)).toBe('code')
    expect(screen.getByRole('link', { name: /onboarding.action.scan/ }).getAttribute('href')).toBe('/settings?tab=workspace')

    fireEvent.click(screen.getByRole('button', { name: 'onboarding.done' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(localStorage.getItem(ONBOARD_DONE_KEY)).toBe('1')
  })

  it('stays gone after skip, even on a fresh mount', () => {
    const view = renderGuide()
    act(() => openFirstRunGuide())
    fireEvent.click(screen.getByRole('button', { name: 'onboarding.skip' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    view.unmount()
    renderGuide()
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('can be reopened from settings', () => {
    localStorage.setItem(ONBOARD_DONE_KEY, '1')
    renderGuide()
    expect(screen.queryByRole('dialog')).toBeNull()
    act(() => openFirstRunGuide())
    expect(screen.getByRole('dialog')).toBeTruthy()
    expect(screen.getByText('onboarding.scenarioTitle')).toBeTruthy()
  })

  it('offers configuration instead of a false "connected" state', async () => {
    mockGetConfig.mockResolvedValue({ config: {}, scan_roots: [] })
    renderGuide()
    act(() => openFirstRunGuide())
    fireEvent.click(screen.getByRole('button', { name: /onboarding.scenario.explore/ }))
    fireEvent.click(screen.getByRole('button', { name: 'onboarding.next' }))
    expect(await screen.findByText('onboarding.aiMissing')).toBeTruthy()
    await waitFor(() => {
      expect(screen.getByRole('link', { name: 'onboarding.aiConfigure' }).getAttribute('href')).toBe('/settings?tab=model')
    })
  })
})
