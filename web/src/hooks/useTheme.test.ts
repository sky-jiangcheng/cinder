import { describe, it, expect, beforeEach } from 'vitest'
import { renderHook, act } from '@testing-library/react'
import { useTheme, useAppearanceKey } from './useTheme'

beforeEach(() => {
  for (const attr of ['data-theme', 'data-palette', 'data-density']) {
    document.documentElement.removeAttribute(attr)
  }
})

describe('useTheme', () => {
  it('reports the effective mode', () => {
    document.documentElement.setAttribute('data-theme', 'dark')
    const { result } = renderHook(() => useTheme())
    expect(result.current).toBe('dark')
  })

  it('does not change when only the palette changes', async () => {
    // This is exactly why token-reading surfaces need useAppearanceKey: the
    // snapshot is unchanged, so useSyncExternalStore skips the re-render.
    document.documentElement.setAttribute('data-theme', 'light')
    document.documentElement.setAttribute('data-palette', 'graphite')
    const { result } = renderHook(() => useTheme())
    const before = result.current
    await act(async () => {
      document.documentElement.setAttribute('data-palette', 'warm')
    })
    expect(result.current).toBe(before)
  })
})

describe('useAppearanceKey', () => {
  it('changes when only the palette changes', async () => {
    document.documentElement.setAttribute('data-theme', 'light')
    document.documentElement.setAttribute('data-palette', 'graphite')
    const { result } = renderHook(() => useAppearanceKey())
    const before = result.current
    await act(async () => {
      document.documentElement.setAttribute('data-palette', 'warm')
    })
    expect(result.current).not.toBe(before)
  })

  it('changes when only the density changes', async () => {
    document.documentElement.setAttribute('data-density', 'comfortable')
    const { result } = renderHook(() => useAppearanceKey())
    const before = result.current
    await act(async () => {
      document.documentElement.setAttribute('data-density', 'compact')
    })
    expect(result.current).not.toBe(before)
  })

  it('changes when the mode flips', async () => {
    document.documentElement.setAttribute('data-theme', 'light')
    const { result } = renderHook(() => useAppearanceKey())
    const before = result.current
    await act(async () => {
      document.documentElement.setAttribute('data-theme', 'dark')
    })
    expect(result.current).not.toBe(before)
  })
})
