export type ThemeMode = 'light' | 'dark' | 'system'

/**
 * Appearance is three independent axes, each written to its own attribute on
 * <html>:
 *   data-palette  which colour family (graphite = neutral workbench default,
 *                 warm = ADR-0050 ink/paper/ember)
 *   data-theme    light or dark — the name is kept because 17 selectors, the
 *                 useTheme() hook and two CSS gate tests already read it
 *   data-density  row/control heights — never colours
 * Palette may only override colour, display font and radius tokens; layout and
 * density stay owned by the shell so every palette is equally usable.
 */
export type Palette = 'graphite' | 'warm'
export type Density = 'comfortable' | 'compact'

const STORAGE_KEY = 'repotory-theme'
// Spelling is intentional: this names the key written by builds before the
// GitBoard -> Repotory rename, and migrateLegacyTheme() moves its value over.
// Renaming it would silently reset everyone's theme on upgrade.
const LEGACY_STORAGE_KEY = 'gitboard-theme'

function migrateLegacyTheme() {
  try {
    const legacy = localStorage.getItem(LEGACY_STORAGE_KEY)
    if (legacy !== null && localStorage.getItem(STORAGE_KEY) === null) {
      localStorage.setItem(STORAGE_KEY, legacy)
      localStorage.removeItem(LEGACY_STORAGE_KEY)
    }
  } catch {
    // ignore
  }
}

function getSystemTheme(): 'light' | 'dark' {
  return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
}

const THEME_MODES: readonly ThemeMode[] = ['light', 'dark', 'system']
const PALETTES: readonly Palette[] = ['graphite', 'warm']
const DENSITIES: readonly Density[] = ['comfortable', 'compact']

const PALETTE_KEY = 'repotory-palette'
const DENSITY_KEY = 'repotory-density'

// A stored value we do not recognise (hand-edited, or written by a build that
// knew more palettes) must fall back rather than emit an attribute no
// stylesheet matches — an unmatched attribute silently reverts to :root.
function readStored<T extends string>(key: string, allowed: readonly T[], fallback: T): T {
  try {
    const raw = localStorage.getItem(key)
    if (raw !== null && (allowed as readonly string[]).includes(raw)) return raw as T
  } catch {
    // ignore
  }
  return fallback
}

function writeStored(key: string, value: string) {
  try {
    localStorage.setItem(key, value)
  } catch {
    // ignore
  }
}

export function getEffectiveTheme(mode: ThemeMode): 'light' | 'dark' {
  if (mode === 'system') return getSystemTheme()
  return mode
}

export function getStoredTheme(): ThemeMode {
  migrateLegacyTheme()
  return readStored(STORAGE_KEY, THEME_MODES, 'system')
}

export function storeTheme(mode: ThemeMode) {
  writeStored(STORAGE_KEY, mode)
}

export function applyTheme(mode: ThemeMode) {
  const effective = getEffectiveTheme(mode)
  document.documentElement.setAttribute('data-theme', effective)
}

export function getStoredPalette(): Palette {
  return readStored(PALETTE_KEY, PALETTES, 'graphite')
}

export function storePalette(palette: Palette) {
  writeStored(PALETTE_KEY, palette)
}

export function applyPalette(palette: Palette) {
  document.documentElement.setAttribute('data-palette', palette)
}

export function getStoredDensity(): Density {
  return readStored(DENSITY_KEY, DENSITIES, 'comfortable')
}

export function storeDensity(density: Density) {
  writeStored(DENSITY_KEY, density)
}

export function applyDensity(density: Density) {
  document.documentElement.setAttribute('data-density', density)
}

/**
 * Read a design token's computed value from the document root.
 *
 * Canvas-rendered UI (Chart.js) and inline SVG attributes cannot use CSS
 * classes, so they need the token's real value — including the dark-theme
 * override. Reading it from the cascade (rather than hardcoding a hex per
 * theme) is what keeps those surfaces in sync with the stylesheet.
 * Returns '' when the token is unknown or there is no DOM.
 */
export function cssVar(name: string): string {
  if (typeof window === 'undefined') return ''
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim()
}

/** Current effective theme, read from the attribute applyTheme() sets. */
export function getCurrentTheme(): 'light' | 'dark' {
  if (typeof document === 'undefined') return 'light'
  return document.documentElement.getAttribute('data-theme') === 'dark' ? 'dark' : 'light'
}

export function listenSystemTheme(callback: (theme: 'light' | 'dark') => void) {
  const mql = window.matchMedia('(prefers-color-scheme: dark)')
  const handler = (e: MediaQueryListEvent | MediaQueryList) => {
    callback(e.matches ? 'dark' : 'light')
  }
  mql.addEventListener('change', handler)
  return () => mql.removeEventListener('change', handler)
}
