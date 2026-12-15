import { useCallback, useSyncExternalStore } from 'react'

const ATTRIBUTES = ['data-theme', 'data-palette', 'data-density']

function subscribeToAppearance(cb: () => void) {
  const obs = new MutationObserver(cb)
  obs.observe(document.documentElement, { attributes: true, attributeFilter: ATTRIBUTES })
  return () => obs.disconnect()
}

/**
 * Subscribe to the effective theme (the `data-theme` attribute on <html>).
 *
 * Canvas and inline-SVG surfaces (Chart.js, progress rings) cannot inherit
 * CSS classes, so they must re-read their colors when the theme flips. This
 * hook is how they learn that it happened.
 */
export function useTheme(): 'light' | 'dark' {
  const subscribe = useCallback((cb: () => void) => subscribeToAppearance(cb), [])

  const getSnapshot = useCallback(() => {
    return document.documentElement.getAttribute('data-theme') === 'dark' ? 'dark' : 'light'
  }, [])

  // Server render has no document; treat as light until it hydrates.
  const getServerSnapshot = useCallback(() => 'light' as const, [])

  return useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot)
}

/**
 * A key that changes whenever any appearance axis changes.
 *
 * `useTheme()` alone is not enough for token-reading surfaces: switching
 * palette or density leaves `data-theme` untouched, so its snapshot is
 * unchanged and useSyncExternalStore correctly skips the re-render — leaving
 * canvas colours painted in the old palette. Anything that calls cssVar()
 * should depend on this instead and re-read its tokens.
 */
export function useAppearanceKey(): string {
  const subscribe = useCallback((cb: () => void) => subscribeToAppearance(cb), [])

  const getSnapshot = useCallback(() => {
    const el = document.documentElement
    return `${el.getAttribute('data-palette') ?? ''}|${el.getAttribute('data-theme') ?? ''}|${el.getAttribute('data-density') ?? ''}`
  }, [])

  const getServerSnapshot = useCallback(() => '||', [])

  return useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot)
}
