// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, opts?: { defaultValue?: string }) => opts?.defaultValue ?? key,
  }),
}))

import AppearanceTab from './AppearanceTab'

const renderTab = () => {
  const onThemeChange = vi.fn()
  const showMessage = vi.fn()
  render(
    <AppearanceTab themeMode="light" onThemeChange={onThemeChange} showMessage={showMessage} />,
  )
  return { onThemeChange, showMessage }
}

beforeEach(() => {
  localStorage.clear()
  for (const attr of ['data-theme', 'data-palette', 'data-density']) {
    document.documentElement.removeAttribute(attr)
  }
})

describe('AppearanceTab', () => {
  it('offers palette, mode and density as three separate groups', () => {
    renderTab()
    expect(screen.getByText('settings.paletteTitle')).toBeTruthy()
    expect(screen.getByText('settings.modeTitle')).toBeTruthy()
    expect(screen.getByText('settings.densityTitle')).toBeTruthy()
    // 2 palettes + 3 modes + 2 densities
    expect(screen.getAllByRole('button')).toHaveLength(7)
  })

  it('applies and stores the chosen palette', () => {
    renderTab()
    fireEvent.click(screen.getByText('settings.palettes.warm'))
    expect(document.documentElement.getAttribute('data-palette')).toBe('warm')
    expect(localStorage.getItem('repotory-palette')).toBe('warm')
  })

  it('applies and stores the chosen density', () => {
    renderTab()
    fireEvent.click(screen.getByText('settings.densities.compact'))
    expect(document.documentElement.getAttribute('data-density')).toBe('compact')
    expect(localStorage.getItem('repotory-density')).toBe('compact')
  })

  it('applies the chosen mode and reports it upward', () => {
    const { onThemeChange } = renderTab()
    fireEvent.click(screen.getByText('settings.themes.dark'))
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark')
    expect(localStorage.getItem('repotory-theme')).toBe('dark')
    expect(onThemeChange).toHaveBeenCalledWith('dark')
  })

  it('marks the stored palette and density as the active options', () => {
    localStorage.setItem('repotory-palette', 'warm')
    localStorage.setItem('repotory-density', 'compact')
    renderTab()
    const pressed = (label: string) =>
      screen.getByRole('button', { name: new RegExp(label) }).getAttribute('aria-pressed')
    expect(pressed('settings.palettes.warm')).toBe('true')
    expect(pressed('settings.palettes.graphite')).toBe('false')
    expect(pressed('settings.densities.compact')).toBe('true')
    expect(pressed('settings.densities.comfortable')).toBe('false')
  })
})
