// components/navEntries.ts — the app's top-level entries, grouped.
//
// The list lives here, not inside SideRail, so the active predicates stay
// pure data that can be asserted without a browser.

import type { IconName } from './Icon'

/**
 * Which block of the rail an entry belongs to. The rail is a text nav, so the
 * groups are what keep seven labels scannable; they carry no behaviour.
 */
export type NavGroup = 'workspace' | 'review' | 'system'

export interface NavEntry {
  to: string
  labelKey: string
  /**
   * The name the top bar prints, when it should say more than the rail's
   * two-to-four character label. The rail has to stay scannable, so "首页"
   * is the right width there; the bar has room to say what the page is
   * ("知识库对话台"), and saying it once in the bar is what lets the page
   * drop its own duplicate title block.
   */
  titleKey?: string
  icon: IconName
  group: NavGroup
  active: (pathname: string) => boolean
}

export const NAV_GROUPS: { key: NavGroup; labelKey: string }[] = [
  { key: 'workspace', labelKey: 'nav.groups.workspace' },
  { key: 'review', labelKey: 'nav.groups.review' },
  { key: 'system', labelKey: 'nav.groups.system' },
]

export const NAV_ENTRIES: NavEntry[] = [
  { to: '/', labelKey: 'nav.home', titleKey: 'home.consoleTitle', icon: 'home', group: 'workspace', active: p => p === '/' },
  { to: '/inbox', labelKey: 'nav.inbox', titleKey: 'inbox.title', icon: 'layers', group: 'workspace', active: p => p.startsWith('/inbox') },
  { to: '/dashboard', labelKey: 'nav.dashboard', icon: 'grid', group: 'workspace', active: p => p.startsWith('/dashboard') || p.startsWith('/project') },
  { to: '/knowledge', labelKey: 'nav.knowledge', icon: 'book', group: 'workspace', active: p => p.startsWith('/knowledge') || p.startsWith('/wiki') },
]

// The three secondary destinations are no longer top-level rows in the rail
// (ADR-0089): the rail foot is one direct Settings link, Review lives in the
// Inbox's Review tab, Code Review is linked from Settings' left list. These
// entries stay here so entryForPath can still resolve top-bar titles and deep
// links (/settings, /review, /code-review) keep working.
export const SYSTEM_ENTRIES: NavEntry[] = [
  { to: '/settings', labelKey: 'nav.settings', icon: 'settings', group: 'system', active: p => p.startsWith('/settings') },
  { to: '/review', labelKey: 'nav.review', icon: 'check', group: 'review', active: p => p.startsWith('/review') },
  { to: '/code-review', labelKey: 'nav.codeReview', icon: 'shield', group: 'review', active: p => p.startsWith('/code-review') },
]

const ALL_ENTRIES = [...NAV_ENTRIES, ...SYSTEM_ENTRIES]

/**
 * The entry a path belongs to.
 *
 * A path that belongs to no entry falls back to the home entry: the bot
 * still has to answer something, and the console is the one place that can
 * answer anything.
 */
export function entryForPath(pathname: string): NavEntry {
  return ALL_ENTRIES.find(e => e.active(pathname)) ?? NAV_ENTRIES[0]
}
