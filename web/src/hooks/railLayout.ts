// hooks/railLayout.ts — the left rail's folded state, shared by the rail and
// the window bar.
//
// Why a store instead of local state in SideRail: the window bar (TopBar) now
// carries the panel-switch that folds the rail (qoder-style compact top row),
// while the rail itself renders at one of two widths from the same flag. Two
// components, one boolean. A CustomEvent would miss whichever mounted second;
// lifting it into App means threading a prop through the shell for a single
// preference. A one-slot store with subscribe (the same shape as theme.ts and
// assistantCards.ts) gives both readers the value on first render and on every
// later toggle.

import { useSyncExternalStore } from 'react'

const RAIL_KEY = 'repotory:rail-collapsed'

function read(): boolean {
  try {
    return localStorage.getItem(RAIL_KEY) === '1'
  } catch {
    return false
  }
}

let collapsed = read()
const listeners = new Set<() => void>()

function emit() {
  for (const l of listeners) l()
}

export function getRailCollapsed(): boolean {
  return collapsed
}

export function subscribeRailCollapsed(cb: () => void): () => void {
  listeners.add(cb)
  return () => { listeners.delete(cb) }
}

export function setRailCollapsed(next: boolean): void {
  if (collapsed === next) return
  collapsed = next
  try {
    localStorage.setItem(RAIL_KEY, next ? '1' : '0')
  } catch {
    // A rail that forgets its fold is not worth an error.
  }
  emit()
}

export function toggleRailCollapsed(): void {
  setRailCollapsed(!collapsed)
}

export function useRailCollapsed(): boolean {
  return useSyncExternalStore(subscribeRailCollapsed, getRailCollapsed, getRailCollapsed)
}
