import { beforeEach, describe, expect, it } from 'vitest'
import {
  cardFromSearchHit,
  knowledgeHref,
  matchProjects,
  citedEvidenceItems,
  reconcileCitedCards,
  serializeDialogue,
  loadDialogue,
  loadScope,
  saveScope,
  filedPageHref,
  type DialogueMessage,
} from './HomeKnowledgeAssistant'
import type { Project } from '../../api/types'
import type { EvidenceItem, SearchHit } from '../../api/client'

function project(id: number, name: string): Project {
  return {
    id, name, root_path: `/workspace/${name}`, level_override: 0,
    is_auto_grouped: false, is_starred: false, created_at: '',
    repo_count: 0, total_added: 0, total_deleted: 0,
    my_added: 0, my_deleted: 0, my_files: 0,
    my_added_7d: 0, is_workday: true, below_standard: false,
  }
}

describe('matchProjects', () => {
  const projects = [project(137, 'MiddlePlatform'), project(9, 'Script')]

  it('does not pull in the project a cited note belongs to', () => {
    // The answer names Midplatform; the retrieved note lives under Script.
    // Script must not surface as an "involved project" — its badge on the
    // knowledge card already carries that provenance.
    expect(matchProjects('Midplatform 今日提交量', '', projects, 0).map(p => p.id)).toEqual([])
  })

  it('matches a project named explicitly in the question or answer', () => {
    expect(matchProjects('Script 项目最近做了什么', '', projects, 0).map(p => p.id)).toEqual([9])
    expect(matchProjects('统计呢', 'MiddlePlatform 今日 0 提交', projects, 0).map(p => p.id)).toEqual([137])
  })

  it('keeps the scoped project even when the question names another', () => {
    expect(matchProjects('Midplatform 呢', '', projects, 9).map(p => p.id)).toEqual([9])
  })

  it('does not match a project name that is only part of a longer word', () => {
    // "JavaScript" / "typescript" contain "script" — a bare substring test
    // would surface the Script project on a question that never meant it.
    expect(matchProjects('为什么 JavaScript 这样写', '', projects, 0).map(p => p.id)).toEqual([])
    expect(matchProjects('typescript 类型体操', '', projects, 0).map(p => p.id)).toEqual([])
    // A real, standalone mention still matches (space / CJK boundary).
    expect(matchProjects('Script 仓库的构建', '', [project(9, 'Script')], 0).map(p => p.id)).toEqual([9])
    expect(matchProjects('讲讲Script项目', '', [project(9, 'Script')], 0).map(p => p.id)).toEqual([9])
  })
})

describe('citedEvidenceItems — the answer cites, not the whole retrieval pool', () => {
  const pool = [
    item({ ref: 'N1', id: 1, title: '重试策略' }),
    item({ ref: 'N2', id: 2, title: '退避算法' }),
    item({ ref: 'P1', type: 'page', id: 3, title: '网关设计' }),
    item({ ref: 'N4', id: 4, title: '无关的超时配置' }),
  ]

  it('keeps only the items the answer actually cites, by ref', () => {
    expect(citedEvidenceItems('根据退避 [N2] 与网关 [P1] 的结论', pool).map(x => x.id)).toEqual([2, 3])
  })

  it('returns empty when the answer cites nothing — the pool is not the citation', () => {
    // A fact answered straight from a stats tool carries no evidence refs.
    // Showing all four candidates would be exactly the "引用与实际不符" bug.
    expect(citedEvidenceItems('昨日提交量是 26 次。', pool)).toEqual([])
  })

  it('ignores fabricated refs that are not in this retrieval', () => {
    expect(citedEvidenceItems('见 [N99] 的说明', pool)).toEqual([])
  })

  it('is case-insensitive on the label', () => {
    expect(citedEvidenceItems('见 [p1] 与 [n1]', pool).map(x => x.id)).toEqual([1, 3])
  })

  it('drops a trailing Sources manifest so it cannot resurrect the whole pool', () => {
    const answer = '退避见 [N2]。\n\nSources:\n[N1] 重试策略\n[N2] 退避算法\n[P1] 网关设计\n[N4] 无关的超时配置'
    expect(citedEvidenceItems(answer, pool).map(x => x.id)).toEqual([2])
  })
})

describe('reconcileCitedCards — old snapshots converge on load', () => {
  const pool = [item({ ref: 'N1', id: 1 }), item({ ref: 'N2', id: 2 })]
  const evidence = { items: pool, dropped: 0, elapsed_ms: 0, truncated: false }

  it('narrows an answered message that stored the whole candidate pool', () => {
    const stale = msg({ id: 'a', role: 'assistant', content: '看 [N1]。', evidence, knowledgeCards: pool, kind: 'ask' })
    expect(reconcileCitedCards(stale).knowledgeCards?.map(x => x.id)).toEqual([1])
  })

  it('leaves a local-fallback message (no evidence) untouched — its cards are the hit list', () => {
    const fallback = msg({ id: 'a', role: 'assistant', content: '本地检索结果', knowledgeCards: pool, localFallback: true })
    expect(reconcileCitedCards(fallback).knowledgeCards?.map(x => x.id)).toEqual([1, 2])
  })

  it('is idempotent', () => {
    const stale = msg({ id: 'a', role: 'assistant', content: '看 [N2]。', evidence, knowledgeCards: pool, kind: 'ask' })
    const once = reconcileCitedCards(stale)
    expect(reconcileCitedCards(once)).toEqual(once)
  })
})

function hit(over: Partial<SearchHit>): SearchHit {
  return {
    type: 'note',
    id: 7,
    project_id: 3,
    project_name: 'CBiPay',
    title: '重试策略',
    snippet: '…',
    updated_at: '2026-10-20T00:00:00Z',
    ...over,
  }
}

function item(over: Partial<EvidenceItem>): EvidenceItem {
  return {
    ref: 'N1',
    type: 'note',
    id: 7,
    title: '重试策略',
    kind: 'knowledge',
    snippet: '…',
    rank: 1,
    ...over,
  }
}

describe('cardFromSearchHit', () => {
  it('keeps a note hit as a note card', () => {
    const card = cardFromSearchHit(hit({ type: 'note' }), 0, 'CBiPay')
    expect(card).toMatchObject({ ref: 'N1', type: 'note', kind: 'knowledge', project_name: 'CBiPay', rank: 1 })
  })

  it('keeps a todo hit as a todo card instead of flattening it to a note', () => {
    const card = cardFromSearchHit(hit({ type: 'todo', id: 12 }), 0)
    expect(card).toMatchObject({ ref: 'T1', type: 'todo', kind: 'todo', id: 12 })
  })
})

// ADR-0056: the console is a lazy route, so a top-level tab switch unmounts it.
// Pinned literal on purpose — renaming the key without a migration silently
// abandons every existing user's saved conversation.
const HISTORY_KEY = 'repotory.home.dialogue.v1'

function msg(over: Partial<DialogueMessage> = {}): DialogueMessage {
  return { id: 'm1', role: 'user', content: 'hello', timestamp: '10:00', ...over }
}

describe('dialogue snapshot (ADR-0056)', () => {
  beforeEach(() => localStorage.clear())

  it('survives a remount: what was serialized is what comes back', () => {
    const messages = [
      msg(),
      msg({ id: 'm2', role: 'assistant', content: 'answer', knowledgeCards: [], kind: 'ask' }),
    ]
    localStorage.setItem(HISTORY_KEY, serializeDialogue(messages))
    expect(loadDialogue()).toEqual(messages)
  })

  it('never persists a streaming draft', () => {
    const json = serializeDialogue([
      msg(),
      msg({ id: 'm2', role: 'assistant', content: 'partial', isStreaming: true }),
    ])
    const saved = JSON.parse(json)
    expect(saved).toHaveLength(1)
    localStorage.setItem(HISTORY_KEY, json)
    expect(loadDialogue()).toEqual([msg()])
    // A snapshot written by an older build may still contain a draft.
    localStorage.setItem(HISTORY_KEY, JSON.stringify([msg({ id: 'm2', role: 'assistant', isStreaming: true })]))
    expect(loadDialogue()).toEqual([])
  })

  it('caps the snapshot so evidence cards cannot grow it without bound', () => {
    const many = Array.from({ length: 80 }, (_, i) => msg({ id: `m${i}` }))
    const saved = JSON.parse(serializeDialogue(many))
    expect(saved).toHaveLength(50)
    expect(saved[0].id).toBe('m30')
    expect(saved[49].id).toBe('m79')
  })

  it('ignores corrupt, non-array and malformed snapshots', () => {
    localStorage.setItem(HISTORY_KEY, '{not json')
    expect(loadDialogue()).toEqual([])
    localStorage.setItem(HISTORY_KEY, JSON.stringify({ nope: true }))
    expect(loadDialogue()).toEqual([])
    localStorage.setItem(HISTORY_KEY, JSON.stringify([{ id: 1 }, null, msg(), { id: 'x', role: 'bot' }]))
    expect(loadDialogue()).toEqual([msg()])
  })
})

describe('knowledgeHref', () => {
  it('deep-links a note to its own page', () => {
    expect(knowledgeHref(item({ project_id: 3, id: 7 }), 0)).toBe('/note/7')
  })

  it('lands a todo on the todos tab — a todo id is not a note id', () => {
    const href = knowledgeHref(item({ type: 'todo', kind: 'todo', project_id: 3, id: 12 }), 0)
    expect(href).toBe('/inbox?tab=todos&project=3')
    expect(href).not.toContain('noteId')
  })

  it('needs the fallback project only for todo cards — a note has its own address', () => {
    // A note is addressed by its id alone (ADR-0078), so a hit with no project
    // still lands on the note rather than on a guessed project's notes tab.
    expect(knowledgeHref(item({ project_id: 0 }), 9)).toBe('/note/7')
    expect(knowledgeHref(item({ type: 'todo', kind: 'todo', project_id: 0 }), 9)).toBe('/inbox?tab=todos&project=9')
  })

  it('sends a page to its wiki entry, not to the project list', () => {
    expect(knowledgeHref(item({ type: 'page', project_id: 5 }), 9)).toBe('/wiki/7')
    expect(knowledgeHref(item({ type: 'page', project_id: 0 }), 9)).toBe('/wiki/7')
  })
})

describe('knowledge-scope persistence — remember the last project', () => {
  beforeEach(() => localStorage.clear())

  it('defaults to the whole library when nothing was chosen yet', () => {
    expect(loadScope()).toBe(0)
  })

  it('remembers a chosen project across a remount', () => {
    saveScope(7)
    expect(loadScope()).toBe(7)
  })

  it('lets the author go back to the whole library', () => {
    saveScope(7)
    saveScope(0)
    expect(loadScope()).toBe(0)
  })

  it('falls back to whole library on corrupt or negative stored values', () => {
    localStorage.setItem('repotory.home.scope.v1', 'not-a-number')
    expect(loadScope()).toBe(0)
    localStorage.setItem('repotory.home.scope.v1', '-3')
    expect(loadScope()).toBe(0)
  })
})

describe('filedPageHref — where a just-filed page sends its author', () => {
  // The URL is the contract between the console that files the page and the
  // Review page that highlights it (Review.tsx reads `pageId`). Test the pure
  // function directly: an earlier version read the component source with
  // readFileSync and regex-matched the navigate(...) string, which broke on
  // any harmless rewrite (renaming, refactor, quote style) while proving very
  // little about the actual behaviour.
  it('deep-links the new page id into the review queue', () => {
    expect(filedPageHref(42)).toBe('/review?pageId=42')
  })

  it('never leaves the pageId ambiguous', () => {
    // No separate detail route exists for a pending page; the id must be in
    // the URL or the reviewer has no way to find the row they just filed.
    expect(filedPageHref(0)).toBe('/review?pageId=0')
    expect(filedPageHref(11)).not.toContain('wiki')
  })
})
