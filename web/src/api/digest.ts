// api/digest.ts — the opt-in weekly digest shown on the inbox and the rail dot.
//
// It deliberately has no backend counterpart. The three feeds it summarizes
// (handoffs, ADRs, unreviewed high findings) all have list endpoints already,
// and the subscription is a UI preference: no table, no migration, no agent
// surface to police. Aggregating here keeps the promise honest — the digest
// can only show what the underlying pages would show if opened directly.

import { browseWikiPages, latestReviewReport, listHandoffTimeline } from './client'
import type { HandoffTimelineEntry, ReviewFinding, WikiPageSummary } from './types'

export type DigestSource = 'handoff' | 'adr' | 'alert'
export const DIGEST_SOURCES: DigestSource[] = ['handoff', 'adr', 'alert']

export interface DigestItem {
  key: string
  title: string
  detail: string
  to: string
}

export interface Digest {
  weekStart: string
  items: Record<DigestSource, DigestItem[]>
}

export interface DigestConfig {
  enabled: boolean
  sources: DigestSource[]
  /** weekStart already acknowledged; empty means nothing has been read. */
  seen: string
}

const STORAGE_KEY = 'repotory:digest'
const CHANGE_EVENT = 'cinder:digest-change'

export function readDigestConfig(): DigestConfig {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (raw) {
      const v = JSON.parse(raw)
      return {
        enabled: v.enabled === true,
        sources: Array.isArray(v.sources)
          ? DIGEST_SOURCES.filter(k => v.sources.includes(k))
          : DIGEST_SOURCES.slice(),
        seen: typeof v.seen === 'string' ? v.seen : '',
      }
    }
  } catch {
    // A corrupt preference must never keep the rail from rendering.
  }
  return { enabled: false, sources: DIGEST_SOURCES.slice(), seen: '' }
}

export function writeDigestConfig(next: DigestConfig): void {
  localStorage.setItem(STORAGE_KEY, JSON.stringify(next))
  window.dispatchEvent(new Event(CHANGE_EVENT))
}

export function onDigestChange(fn: () => void): () => void {
  window.addEventListener(CHANGE_EVENT, fn)
  return () => window.removeEventListener(CHANGE_EVENT, fn)
}

/** Local Monday, YYYY-MM-DD — the same week boundary the weekly report uses. */
export function digestWeekStart(now = new Date()): string {
  const d = new Date(now.getFullYear(), now.getMonth(), now.getDate())
  d.setDate(d.getDate() - (d.getDay() || 7) + 1)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`
}

const inWeek = (stamp: string, since: string) => (stamp || '').slice(0, 10) >= since
const isADR = (p: WikiPageSummary) => p.kind === 'adr' || /^ADR-\d+/i.test(p.title)

/** Three independent feeds; one failing feed degrades to an empty section. */
export async function loadDigest(): Promise<Digest> {
  const since = digestWeekStart()
  const [notes, pages, report] = await Promise.all([
    listHandoffTimeline(60).catch(() => [] as HandoffTimelineEntry[]),
    browseWikiPages(0, 200).catch(() => [] as WikiPageSummary[]),
    latestReviewReport().catch(() => ({ findings: [] as ReviewFinding[] })),
  ])
  return {
    weekStart: since,
    items: {
      handoff: notes.filter(n => inWeek(n.updated_at, since)).map(n => ({
        key: `note:${n.note_id}`,
        title: n.title,
        detail: n.project_name,
        to: `/note/${n.note_id}`,
      })),
      adr: pages.filter(p => isADR(p) && inWeek(p.updated_at, since)).map(p => ({
        key: `wiki:${p.id}`,
        title: p.title,
        detail: p.slug,
        to: `/wiki/${p.id}`,
      })),
      // A finding has no timestamp of its own; the report is the latest run,
      // so this is "what the last review flagged", not a new finding today.
      alert: (report.findings ?? [])
        .filter(f => f.severity === 'high' && f.verdict !== 'dismissed')
        .map(f => ({
          key: `finding:${f.id}`,
          title: f.message,
          detail: f.file_path,
          to: '/code-review',
        })),
    },
  }
}

export function digestCount(digest: Digest, sources: DigestSource[]): number {
  return sources.reduce((n, k) => n + digest.items[k].length, 0)
}

export function isDigestUnread(config: DigestConfig, digest: Digest): boolean {
  return config.enabled && config.seen !== digest.weekStart && digestCount(digest, config.sources) > 0
}
