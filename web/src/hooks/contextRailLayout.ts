// hooks/contextRailLayout.ts — whether the right context rail shows at all.
//
// This is a second, coarser preference than the rail's own folded/open state
// (see App.tsx's `repotory:context-rail-collapsed`): folded still leaves the
// 28px handle and its pending count, while hiding removes the whole column.
//
// Same one-slot store shape as railLayout.ts: the shell (App) reads the flag
// to mount or omit the rail, and the Appearance settings panel writes it.
// A lifted prop would thread through the whole shell for one boolean, and a
// CustomEvent would miss whichever reader mounted second; the store gives
// both the value on first render and on every later toggle.

import { useSyncExternalStore } from 'react'

const RAIL_KEY = 'repotory-context-rail-visible'

function read(): boolean {
  try {
    const raw = localStorage.getItem(RAIL_KEY)
    // First run keeps the rail; only an explicit "0" hides it.
    return raw !== '0'
  } catch {
    return true
  }
}

let visible = read()
const listeners = new Set<() => void>()

function emit() {
  for (const l of listeners) l()
}

export function getContextRailVisible(): boolean {
  return visible
}

export function subscribeContextRailVisible(cb: () => void): () => void {
  listeners.add(cb)
  return () => { listeners.delete(cb) }
}

export function setContextRailVisible(next: boolean): void {
  if (visible === next) return
  visible = next
  try {
    localStorage.setItem(RAIL_KEY, next ? '1' : '0')
  } catch {
    // A rail that forgets its preference is not worth an error.
  }
  emit()
}

export function useContextRailVisible(): boolean {
  return useSyncExternalStore(subscribeContextRailVisible, getContextRailVisible, getContextRailVisible)
}
