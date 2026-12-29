import { useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import Icon from '../../components/Icon'
import {
  askAIWithEvidenceStream,
  // The answer path needs one complete evidence set before it can render
  // anything — a half-answered question is not a partial answer — so it is the
  // only retrieval the console makes. The hit list lives on the knowledge page.
  searchAll,
  createNoteWithMeta,
  fileAnswerAsPage,
  getConfig,
  listAllTags,
  listSkills,
  recordAnswerFeedback,
  type AskHistoryTurn,
  type Project,
  type SkillRecord,
  type Evidence,
  type EvidenceItem,
  type SearchHit,
  type SkillArtifact,
} from '../../api/client'
import { useRenderedMarkdown } from '../../hooks/useRenderedMarkdown'
import { renderMarkdown, splitThinking } from '../../utils/markdown'
import type { PushToast } from '../../hooks/useToast'
import { publishAssistantCards } from '../../hooks/assistantCards'
import SkillPicker from './SkillPicker'
import s from './HomeKnowledgeAssistant.module.css'

// 首页对话台（ADR-0038 决策 2、3）。
//
// 这一版把首页从「四块性质不同的东西各做一半的杂烩」改成一台整页对话台：
//
//   - 空闲态：整页居中一个大输入框 + 三源合并的推荐区；
//   - 发起后：输入区常驻页面底部，对话流是页面**唯一**的滚动区。
//
// 布局由「有没有对话」决定，不是一个展开动画——旧版是一张 min-height 520px
// 的卡片，内部 .chatStream 还要自带 max-height: 580px 的滚动，嵌在会滚动的
// 页面里，于是问得越多越得滚两遍。
//
// 这台对话台只做一件事：回答。它曾经还有一个「搜」模式——同一个输入框换个
// 开关就变成检索框，命中列表按项目分组画在对话流里。那是知识库搜索的第二个
// 副本（那边本来就是跨项目的，还带作用域、标签筛选与语义开关），两处结果集
// 不一样，用户没法判断该信哪一个。现在检索只发生在知识库页：?q= 深链与热门
// 标签都把人送过去，这里不再有第二个搜索入口。

export interface DialogueMessage {
  id: string
  role: 'user' | 'assistant'
  content: string
  timestamp: string
  scopeProjectId?: number
  scopeProjectName?: string
  isStreaming?: boolean
  evidence?: Evidence
  projectCards?: Project[]
  knowledgeCards?: EvidenceItem[]
  /** 旧版本的检索消息标记。只为在 loadDialogue 里认出并丢弃它们而保留。 */
  kind?: 'ask' | 'search'
  /** 未配置 AI 端点时的本地回退——这条回复是关键词匹配，不是答案。 */
  localFallback?: boolean
  /** Server hit finish_reason=length: the text is a half-answer. */
  truncated?: boolean
  /** The ask failed mid-way: the visible text is a partial, not a full answer. */
  errorMessage?: string
  /** The ask failed (with or without a partial): offers a model switch. */
  failed?: boolean
  /** The question this answer belongs to; a continued answer inherits it. */
  question?: string
  /** Local mirror of the recorded vote, kept with the dialogue snapshot. */
  feedback?: -1 | 1
  /** The ask's tool activity, DSH-style: one folded row per call, shown above the answer. */
  steps?: ToolStep[]
  /** Files the model generated during the ask (skill workspace files / report dir). */
  artifacts?: SkillArtifact[]
}

/**
 * One tool call the ask performed. `args` is the raw argument JSON the model
 * emitted; `result` is the content string the model received (error JSON
 * included, capped by the backend). A step is `running` until its result
 * arrives; `error` marks a call the registry answered with an error.
 */
export interface ToolStep {
  id: string
  name: string
  args?: string
  result?: string
  status: 'running' | 'done' | 'error'
}

// The console stays mounted after its first visit, so tab switches preserve the
// live stream. localStorage is the reload snapshot; streaming drafts are excluded
// because there is no stream to resume after a reload.
const HISTORY_KEY = 'repotory.home.dialogue.v1'
const HISTORY_LIMIT = 50

// The knowledge-scope selector remembers the project the author last asked
// about. Default (no record yet) stays 0 = whole library; after that the
// choice follows the user instead of snapping back to the widest scope every
// time the console mounts. Kept separate from the dialogue snapshot so clearing
// the chat does not also reset where they were looking.
const SCOPE_KEY = 'repotory.home.scope.v1'

export function loadScope(): number {
  try {
    const raw = localStorage.getItem(SCOPE_KEY)
    if (raw === null) return 0
    const id = Number(raw)
    return Number.isInteger(id) && id >= 0 ? id : 0
  } catch {
    return 0
  }
}

export function saveScope(projectId: number): void {
  try {
    localStorage.setItem(SCOPE_KEY, String(projectId))
  } catch {
    // Quota / private mode: the in-memory choice still works for this session.
  }
}

/**
 * Answers sometimes arrive with a plain "⚠️ 注意:" paragraph. The renderer
 * already owns a callout surface for `> [!WARNING]`; converting that leading
 * marker (and the lines that continue it) gives the warning a real boundary
 * without rewriting the answer's words. A blank line, rule, heading or list
 * ends the warning block — anything else stays inside it.
 */
export function normalizeAnswerMarkdown(content: string, warningTitle: string): string {
  if (!content) return content
  // The CJK branches here RECOGNISE model output, they do not render UI text:
  // the words are what a Chinese answer may literally start with, so they are
  // written as escapes to keep them visibly separate from translatable copy.
  const warningStart = /^\s*(?:\u26a0\ufe0f?|\u26a0)\s*(?:\u6ce8\u610f|Note)?\s*[:\uff1a]?\s*(.*)$/
  const out: string[] = []
  let inWarning = false
  for (const line of content.split('\n')) {
    const hit = line.match(warningStart)
    if (hit?.[1]?.trim()) {
      if (inWarning) out.push('')
      out.push(`> [!WARNING] ${warningTitle}`, `> ${hit[1].trim()}`)
      inWarning = true
      continue
    }
    const trimmed = line.trim()
    if (inWarning) {
      if (
        !trimmed ||
        trimmed.startsWith('---') ||
        trimmed.startsWith('>') ||
        /^#{1,6}\s/.test(trimmed) ||
        /^[-*]\s/.test(trimmed)
      ) {
        out.push('')
        inWarning = false
      } else {
        out.push(`> ${trimmed}`)
        continue
      }
    }
    out.push(line)
  }
  return out.join('\n')
}

export function serializeDialogue(messages: DialogueMessage[]): string {
  return JSON.stringify(messages.filter(m => !m.isStreaming).slice(-HISTORY_LIMIT))
}

export function loadDialogue(): DialogueMessage[] {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(HISTORY_KEY) || '[]')
    if (!Array.isArray(parsed)) return []
    return parsed.filter(
      (m): m is DialogueMessage =>
        !!m &&
        typeof m.id === 'string' &&
        (m.role === 'user' || m.role === 'assistant') &&
        typeof m.content === 'string' &&
        !m.isStreaming &&
        // 搜索消息在旧版本里存在过。首页不再画命中列表，留着它们只会渲染成
        // 一个个空回答——读历史时顺手丢掉，不必等用户清一次对话。
        m.kind !== 'search',
    ).map(reconcileCitedCards)
  } catch {
    return []
  }
}

/**
 * How many earlier exchanges ride along with the next question.
 *
 * Eight is the server's own ceiling (service.askHistoryMaxTurns) and a prompt
 * budget, not a UI rule: every turn adds a whole answer the model must read
 * before it can answer the new one. The tail is what a follow-up refers to, so
 * the oldest turns are the ones left out.
 */
export const ASK_HISTORY_TURNS = 8

/**
 * The tail of this console's dialogue, in the shape the ask endpoint continues
 * from.
 *
 * Only answered ask turns from the SAME scope: a search result is not something
 * the model said, a local fallback is a match list wearing a warning label, and
 * an answer about another project is exactly the context that makes a follow-up
 * answer about the wrong repository. The question is the recorded one when the
 * turn has it (a continued answer inherits its parent's), otherwise the user
 * bubble directly above.
 */
export function askHistoryFromDialogue(
  messages: DialogueMessage[],
  scopeProjectId: number,
): AskHistoryTurn[] {
  const turns: AskHistoryTurn[] = []
  for (let i = 0; i < messages.length; i++) {
    const m = messages[i]
    if (m.role !== 'assistant' || m.kind === 'search') continue
    if (m.isStreaming || m.localFallback) continue
    if ((m.scopeProjectId ?? 0) !== scopeProjectId) continue
    const answer = (m.content ?? '').trim()
    if (!answer) continue
    const above = messages[i - 1]
    const question = (m.question || (above?.role === 'user' ? above.content : '')).trim()
    if (!question) continue
    turns.push({ question, answer })
  }
  return turns.slice(-ASK_HISTORY_TURNS)
}

interface Props {
  active?: boolean
  projects: Project[]
  onToast: PushToast
  onGoToSettings: () => void
}

// Local (no-AI) fallback cards come from SearchAll, which mixes notes and todos,
// so the hit's own type is carried through rather than flattened to 'note'.
export function cardFromSearchHit(hit: SearchHit, index: number, projectName?: string): EvidenceItem {
  return {
    ref: hit.type === 'note' ? `N${index + 1}` : `T${index + 1}`,
    type: hit.type,
    id: hit.id,
    project_id: hit.project_id,
    project_name: projectName,
    title: hit.title,
    kind: hit.type === 'note' ? 'knowledge' : 'todo',
    snippet: hit.snippet,
    rank: index + 1,
  }
}

// A todo has no per-row deep link — ProjectDetail only focuses ?noteId=, so an
// id there would open the notes tab and highlight the note that happens to
// share the number. Landing on the todos tab is the same rule the Knowledge
// page uses (Knowledge.tsx). A note, by contrast, has an address of its own
// (/note/:id, ADR-0078) — it no longer travels through the project it lives in.
export function knowledgeHref(item: EvidenceItem, fallbackProjectId: number): string {
  if (item.type === 'page') return `/wiki/${item.id}`
  if (item.type === 'note') return `/note/${item.id}`
  const pid = item.project_id && item.project_id > 0 ? item.project_id : fallbackProjectId
  return `/inbox?tab=todos${pid > 0 ? `&project=${pid}` : ''}`
}

// Where a just-filed Q&A page sends its author. A filed page lands in the
// review queue (ADR-0015), not the approved wiki — only approved pages have a
// /wiki/:id detail route — so the deep link carries the new page id and the
// Review page highlights that row. Kept as a pure function so the URL contract
// between the two ends is testable without rendering the whole console.
export function filedPageHref(pageId: number): string {
  return `/review?pageId=${pageId}`
}

/**
 * 项目名是否在文本里被「作为一个词」提到，而不是作为更长单词的一段。
 * 无边界的 includes 会把名叫 Script 的项目在 JavaScript / TypeScript 里
 * 命中，把 Go 命中 Google——用户看到的「相关项目」就凭空多出一个。项目名
 * 含中文时前后多是中文字符，本就不在 [a-z0-9] 里，照常命中；ASCII 名
 * 前后是字母或数字时判为词内片段，不算提及。
 */
function mentionsProject(haystack: string, name: string): boolean {
  let from = 0
  for (;;) {
    const at = haystack.indexOf(name, from)
    if (at < 0) return false
    const before = at === 0 ? '' : haystack[at - 1]
    const end = at + name.length
    const after = end >= haystack.length ? '' : haystack[end]
    if (!/[a-z0-9]/.test(before) && !/[a-z0-9]/.test(after)) return true
    from = at + 1
  }
}

/**
 * 把一条问答归到「涉及项目」：只看用户主动选的 scope，以及问题/答案里
 * 明确写出的项目名。刻意不从 evidence 命中的 project_id 反推——一篇讲
 * Midplatform 的笔记若归在 Script 项目下，用户问 Midplatform 就会看到
 * 无关的 Script 项目卡。证据所属项目已写在知识卡片角标上，不再冒充。
 *
 * 匹配走词边界而不是裸子串：项目名 Script 不该被 JavaScript / TypeScript
 * 里的子串命中，否则答案里提一句 JavaScript 就冒出一张 Script 项目卡。
 */
export function matchProjects(
  qText: string,
  ansText: string,
  projects: Project[],
  scopeProjectId: number,
): Project[] {
  const matched = new Map<number, Project>()
  if (scopeProjectId > 0) {
    const p = projects.find(x => x.id === scopeProjectId)
    if (p) matched.set(p.id, p)
  }
  const qLower = qText.toLowerCase()
  const ansLower = ansText.toLowerCase()
  for (const p of projects) {
    const name = p.name.toLowerCase()
    if (name.length >= 2 && (mentionsProject(qLower, name) || mentionsProject(ansLower, name))) {
      matched.set(p.id, p)
    }
  }
  return Array.from(matched.values()).slice(0, 6)
}

/**
 * 回答正文里真正出现的引用标号，对应的 evidence 项才算「本次引用」。
 *
 * res.evidence.items 是检索候选全集（预算允许时可达 12 条 + 交接记录），
 * 喂给模型是让它从中挑选；模型最终只引用其中一部分，甚至一条不引
 * （工具查数型回答）。把候选整批渲染成「引用知识卡片」，用户就会看到
 * 回答根本没用到的知识——这是「引用与实际不符」的直接来源。只认正文里
 * 的 [P#]/[N#] 标号：它们由生成这次回答的检索分配，模型编造的 ref 在
 * items 里找不到，自然丢弃；一条都没引用就返回空集（诚实：没有引用）。
 *
 * 标号大小写归一；本地检索回退（localFallback）的答案本身是命中列表、
 * 没有引用标号，那条路径不调本函数，卡片按命中列表原样展示。
 */
// The citation form the server asks the model for (wiki_evidence.go Render):
// [P#] a wiki page, [N#] a note. [T#] is the local no-AI fallback's todo ref.
const CITATION_RE = /\[([PNT][0-9]+)\]/gi

export function citedEvidenceItems(reply: string, items: EvidenceItem[]): EvidenceItem[] {
  // A model may append a "Sources:" manifest listing EVERY ref it was shown.
  // Those are not in-line citations — counting them would resurrect the whole
  // candidate pool. The server strips the same trailing block before resending
  // an answer as history (stripSourcesSection); do the same here.
  const body = reply.split(/\n\nSources:\n/i)[0]
  const refs = new Set<string>()
  for (const match of body.matchAll(CITATION_RE)) refs.add(match[1].toUpperCase())
  if (refs.size === 0) return []
  return items.filter(it => refs.has(String(it.ref || '').toUpperCase()))
}

/**
 * 读历史快照时把一条消息的知识卡收敛到它正文真正引用的那些。
 *
 * 旧版本把整池候选写进了 localStorage，直接用会让老对话刷新后依旧显示
 * 「全量引用」。本地回退消息没有 evidence（卡片本身就是检索命中列表、不是
 * 引用），保持原样。有 evidence 的助手消息才按引用标号重算，且与 onDone 的
 * 写入规则完全一致——同一条消息读两次结果相同（幂等）。
 */
export function reconcileCitedCards(msg: DialogueMessage): DialogueMessage {
  if (msg.role !== 'assistant' || !msg.evidence) return msg
  return { ...msg, knowledgeCards: citedEvidenceItems(msg.content, msg.knowledgeCards ?? []) }
}

/** 一条检索命中的落点：笔记直接到它自己的详情页（ADR-0078），待办落到收件箱待办页签。 */
export function hitHref(hit: SearchHit): string {
  if (hit.type === 'note') return `/note/${hit.id}`
  if (!hit.project_id || hit.project_id <= 0) return '/knowledge'
  return `/inbox?tab=todos&project=${hit.project_id}`
}

// --- 输入区 -------------------------------------------------------------------

interface ConsoleInputProps {
  variant: 'hero' | 'docked'
  value: string
  placeholder: string
  busy: boolean
  stoppable: boolean
  textareaRef: React.RefObject<HTMLTextAreaElement | null>
  onChange: (value: string) => void
  onSubmit: () => void
  onStop: () => void
  footer: React.ReactNode
  /** Rendered inside the input box, left of the send button. */
  tools?: React.ReactNode
}

/**
 * 同一个输入框的两种尺寸。空闲态是居中的大输入框，发起后是常驻底部的紧凑条。
 *
 * 它必须是模块级的组件而不是渲染期定义的闭包——后者每次渲染都是新函数，
 * React 会把它当成新类型卸载重挂，textarea 会在每敲一个字时丢一次焦点。
 */
function ConsoleInput({
  variant,
  value,
  placeholder,
  busy,
  stoppable,
  textareaRef,
  onChange,
  onSubmit,
  onStop,
  footer,
  tools,
}: ConsoleInputProps) {
  const { t } = useTranslation()
  return (
    <div className={`${s.inputArea} ${variant === 'hero' ? s.inputHero : s.inputDocked}`}>
      <div className={s.inputBox}>
        <textarea
          ref={textareaRef}
          className={s.textarea}
          rows={variant === 'hero' ? 3 : 2}
          value={value}
          onChange={e => onChange(e.target.value)}
          onKeyDown={e => {
            if (e.key === 'Enter' && !e.shiftKey) {
              e.preventDefault()
              onSubmit()
            }
          }}
          placeholder={placeholder}
          aria-label={placeholder}
        />
        {tools}
        {busy && stoppable ? (
          <button
            type="button"
            className={s.sendBtn}
            onClick={onStop}
            title={t('home.stop', { defaultValue: '停止' })}
            aria-label={t('home.stop', { defaultValue: '停止' })}
          >
            <Icon name="close" size={16} />
          </button>
        ) : (
          <button
            type="button"
            className={s.sendBtn}
            onClick={onSubmit}
            disabled={!value.trim() || busy}
            title={t('home.send', { defaultValue: '发送' })}
            aria-label={t('home.send', { defaultValue: '发送' })}
          >
            <Icon name="arrow-up" size={16} />
          </button>
        )}
      </div>
      <div className={s.inputFooter}>{footer}</div>
    </div>
  )
}

// --- 主组件 -------------------------------------------------------------------

export default function HomeKnowledgeAssistant({
  active = true,
  projects,
  onToast,
  onGoToSettings,
}: Props) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()

  const [scopeProjectId, setScopeProjectId] = useState<number>(loadScope)
  // A remembered project can disappear between sessions (deleted / re-scanned).
  // Once projects land, drop a stale id back to the whole-library default so
  // the selector never shows a value with no matching option.
  useEffect(() => {
    if (scopeProjectId === 0 || projects.length === 0) return
    if (!projects.some(p => p.id === scopeProjectId)) {
      setScopeProjectId(0)
      saveScope(0)
    }
  }, [projects, scopeProjectId])
  const [input, setInput] = useState('')
  const [asking, setAsking] = useState(false)
  const [configured, setConfigured] = useState<boolean | null>(null)
  const [messages, setMessages] = useState<DialogueMessage[]>(loadDialogue)
  const [tags, setTags] = useState<string[]>([])
  const [skills, setSkills] = useState<SkillRecord[]>([])
  const [selectedSkill, setSelectedSkill] = useState('')

  // Only enabled packages appear in the picker. Their name + description are
  // listed in every prompt; SKILL.md is injected only when one is selected.
  useEffect(() => {
    let cancelled = false
    listSkills(true)
      .then((list) => {
        if (cancelled) return
        setSkills(list)
        setSelectedSkill(cur => (list.some(sk => sk.name === cur) ? cur : ''))
      })
      .catch(() => { /* skill loading is optional; the console works without it */ })
    return () => { cancelled = true }
  }, [])

  // Debounced: an active stream updates messages once per delta, and writing
  // the full snapshot on every token would dominate the stream.
  useEffect(() => {
    const timer = window.setTimeout(() => {
      try {
        localStorage.setItem(HISTORY_KEY, serializeDialogue(messages))
      } catch {
        // Quota / private mode: the in-memory conversation still works.
      }
    }, 200)
    return () => window.clearTimeout(timer)
  }, [messages])

  // Mirror the newest settled answer into the shell's right rail. Only cards
  // from a finished message go out: a streaming draft's partial cards would
  // make the rail flicker. Clearing the chat clears the rail too.
  useEffect(() => {
    const latest = [...messages].reverse().find(m => m.role === 'assistant' && !m.isStreaming)
    publishAssistantCards({
      projectCards: latest?.projectCards ?? [],
      knowledgeCards: latest?.knowledgeCards ?? [],
      messageId: latest?.id ?? '',
    })
  }, [messages])

  const streamRef = useRef<HTMLDivElement>(null)
  const cancelStreamRef = useRef<(() => void) | null>(null)
  const textareaRef = useRef<HTMLTextAreaElement>(null)

  // Check if AI chat endpoint is configured in settings
  useEffect(() => {
    if (!active) return
    let cancelled = false
    getConfig()
      .then(d => {
        if (cancelled) return
        const c = d.config || {}
        setConfigured(!!(c.ai_chat_base_url && c.ai_chat_model))
      })
      .catch(() => {
        if (!cancelled) setConfigured(false)
      })
    return () => {
      cancelled = true
    }
  }, [active])

  // The idle stage's hot tags. One request, shared with the recommendation row.
  useEffect(() => {
    if (!active) return
    let cancelled = false
    listAllTags()
      .then(tg => { if (!cancelled) setTags(tg ?? []) })
      .catch(() => { if (!cancelled) setTags([]) })
    return () => { cancelled = true }
  }, [active])

  // Auto-scroll the stream as messages change or stream.
  useEffect(() => {
    if (active && streamRef.current && messages.length > 0) {
      streamRef.current.scrollTop = streamRef.current.scrollHeight
    }
  }, [messages, active])

  // Seconds before a silent ask earns a "slow response" hint.
  const SLOW_ASK_SECONDS = 20
  // Seconds since the current ask started — the typing dots alone give zero
  // feedback and a local model's first token can take minutes.
  const [askElapsed, setAskElapsed] = useState(0)
  // Whether the stream has produced ANY delta or tool call yet. Before that
  // the server is still gathering evidence / waiting on the model's first
  // token; telling those phases apart turns an unbounded silent wait into a
  // visible progress with an escape hatch.
  const [askSignal, setAskSignal] = useState(false)
  const askSignalRef = useRef(false)
  const markAskSignal = () => {
    if (!askSignalRef.current) {
      askSignalRef.current = true
      setAskSignal(true)
    }
  }
  useEffect(() => {
    if (!asking) {
      setAskElapsed(0)
      askSignalRef.current = false
      setAskSignal(false)
      return
    }
    const t0 = Date.now()
    const iv = setInterval(() => setAskElapsed(Math.floor((Date.now() - t0) / 1000)), 1000)
    return () => clearInterval(iv)
  }, [asking])

  // --- 搜索不在这张页面上 --------------------------------------------------------
  //
  // 首页只负责回答；命中列表属于知识库——那里的搜索本来就是跨项目的，还带
  // 作用域、标签筛选和「就这条追问」，首页再摆一份，是同一个能力的两张脸。
  //
  // 旧契约 `/search?q=x` → `/?q=x` 曾经在这里直接跑一次检索。现在它只把词
  // 送到知识库：书签、历史记录和 Deep Link 都还带着它，静默丢弃等于把一次
  // 检索变成一个空白首页。
  const urlQuery = searchParams.get('q') ?? ''
  useEffect(() => {
    const q = urlQuery.trim()
    if (!q) return
    navigate(`/knowledge?q=${encodeURIComponent(q)}`, { replace: true })
  }, [urlQuery, navigate])

  // Stop active streaming request
  const handleStop = () => {
    if (cancelStreamRef.current) {
      cancelStreamRef.current()
      cancelStreamRef.current = null
    }
    setAsking(false)
    setMessages(prev =>
      prev.map(m => (m.isStreaming ? { ...m, isStreaming: false } : m)),
    )
  }

  // Clear conversation
  const handleClear = () => {
    handleStop()
    setMessages([])
    try { localStorage.removeItem(HISTORY_KEY) } catch { /* ignore */ }
  }

  // A length-limited answer is a half-sentence. Send the unfinished text back
  // as evidence so the model can pick up mid-thought; the transcript shows a
  // short label instead of the synthetic prompt.
  const handleContinue = (msg: DialogueMessage) => {
    const idx = messages.findIndex(m => m.id === msg.id)
    const question = idx > 0 ? messages[idx - 1].content : ''
    void handleAsk(
      `${t('home.continuePromptPrefix', { defaultValue: 'Continue the answer below from where it stopped' })}\n\nQ: ${question}\n\nPartial answer:\n${msg.content}`,
      t('home.continueLabel', { defaultValue: '继续上一条回答' }),
      msg.question ?? question,
    )
  }

  // Ask the knowledge base. Reuses the existing streaming contract.
  const handleAsk = async (overridePrompt?: string, displayOverride?: string, sourceQuestion?: string) => {
    const promptText = (overridePrompt ?? input).trim()
    if (!promptText || asking) return

    setInput('')
    setAskSignal(false)
    askSignalRef.current = false
    if (cancelStreamRef.current) {
      cancelStreamRef.current()
      cancelStreamRef.current = null
    }

    const targetProject = projects.find(p => p.id === scopeProjectId)
    const userMsgId = `user-${Date.now()}`
    const userMsg: DialogueMessage = {
      id: userMsgId,
      role: 'user',
      content: displayOverride ?? promptText,
      timestamp: new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }),
      scopeProjectId,
      scopeProjectName: targetProject ? targetProject.name : undefined,
      kind: 'ask',
    }

    const assistantMsgId = `ai-${Date.now() + 1}`
    const initialAssistantMsg: DialogueMessage = {
      id: assistantMsgId,
      role: 'assistant',
      content: '',
      timestamp: new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }),
      isStreaming: true,
      scopeProjectId,
      kind: 'ask',
      question: sourceQuestion ?? promptText,
    }

    setMessages(prev => [...prev, userMsg, initialAssistantMsg])
    setAsking(true)

    // Direct LLM mode when configured
    if (configured) {
      // The earlier exchanges of THIS console, read before the new turn is
      // appended: a follow-up ("那 staging 呢？") otherwise reaches a fresh
      // model call with nothing to attach its pronoun to — retrieval matches
      // words, and a follow-up's words match nothing.
      const cancel = askAIWithEvidenceStream(scopeProjectId, promptText, historyTurns, {
      // Multi-round tool use: each round's preamble must not accumulate into
      // the visible message — the final round's text is the answer.
      // The call itself is no longer erased: it becomes a folded process row
      // (DSH's 执行了命令 shape) that stays with the answer in the snapshot.
      onToolCall: (id, name, args) => {
        markAskSignal()
        setMessages(prev =>
          prev.map(m => {
            if (m.id !== assistantMsgId) return m
            const step: ToolStep = { id, name, args, status: 'running' }
            return { ...m, content: '', steps: [...(m.steps ?? []).filter(s => s.id !== id), step] }
          }),
        )
      },
      onToolResult: (id, result) => {
        setMessages(prev =>
          prev.map(m => {
            if (m.id !== assistantMsgId) return m
            const text =
              typeof result === 'string'
                ? result
                : (() => {
                    try {
                      return JSON.stringify(result, null, 2)
                    } catch {
                      return String(result)
                    }
                  })()
            const status: ToolStep['status'] = isToolStepError(result) ? 'error' : 'done'
            return { ...m, steps: (m.steps ?? []).map(s => (s.id === id ? { ...s, result: text, status } : s)) }
          }),
        )
      },
        onDelta: delta => {
          markAskSignal()
          setMessages(prev =>
            prev.map(m =>
              m.id === assistantMsgId ? { ...m, content: m.content + delta } : m,
            ),
          )
        },
        onDone: res => {
          setAsking(false)
          cancelStreamRef.current = null

          const items = res.evidence?.items || []
          // Augment items with project names if missing
          const enrichedItems = items.map(it => {
            if (!it.project_name && it.project_id) {
              const p = projects.find(x => x.id === it.project_id)
              if (p) return { ...it, project_name: p.name }
            }
            return it
          })

          const matchedProjs = matchProjects(promptText, res.reply || '', projects, scopeProjectId)
          // Only the sources the answer actually cited become "引用知识卡片".
          // evidence.items is the retrieval's candidate pool (up to 12 + handoffs);
          // showing all of it renders knowledge the answer never used, which reads
          // as "引用跟实际不符". refs are positional labels from THIS retrieval,
          // so a fabricated [P9] resolves to nothing and is dropped.
          const citedItems = citedEvidenceItems(res.reply || '', enrichedItems)

          setMessages(prev =>
            prev.map(m =>
              m.id === assistantMsgId
                ? {
                    ...m,
                    isStreaming: false,
                    content: res.reply,
                    artifacts: res.artifacts && res.artifacts.length > 0 ? res.artifacts : undefined,
                    truncated: res.truncated ?? false,
                    evidence: res.evidence,
                    projectCards: matchedProjs,
                    knowledgeCards: citedItems,
                  }
                : m,
            ),
          )
        },
        onError: err => {
          setAsking(false)
          cancelStreamRef.current = null
          const errText = err instanceof Error ? err.message : String(err)
          setMessages(prev =>
            prev.map(m =>
              m.id === assistantMsgId
                ? {
                    ...m,
                    isStreaming: false,
                    content: m.content || `${t('ai.sendFailed', { defaultValue: '请求失败' })}: ${errText}`,
                    failed: true,
                    // A toast disappears and the streamed partial stays —
                    // which read as a complete short answer (2026-12-15: a
                    // gateway reset killed the ask after round one). The
                    // failure rides ON the message (strip + retry below);
                    // an empty body already says 请求失败, so no strip there.
                    errorMessage: m.content ? errText : undefined,
                  }
                : m,
            ),
          )
          onToast({
            kind: 'error',
            title: t('ai.sendFailed', { defaultValue: '请求失败' }),
            message: errText,
          })
        },
      }, selectedSkill)
      cancelStreamRef.current = cancel
    } else {
      // Local knowledge search fallback. There is no stream to abort, but the
      // state writes must obey the same stop signal as the stream path: a
      // searchAll resolving after Stop (or after a new question took over the
      // asking slot) must not write stale cards into messages, and its
      // finally must not setAsking(false) — that would kill the replacement
      // question's spinner and elapsed timer mid-flight.
      let cancelled = false
      cancelStreamRef.current = () => { cancelled = true }
      try {
        const hits = await searchAll(promptText)
        if (cancelled) return
        const relevantHits = (hits || [])
          .filter(h => scopeProjectId === 0 || h.project_id === scopeProjectId)
          .slice(0, 8)

        const kCards: EvidenceItem[] = relevantHits.map((h, i) =>
          cardFromSearchHit(h, i, projects.find(proj => proj.id === h.project_id)?.name),
        )

        const matchedProjs = matchProjects(promptText, '', projects, scopeProjectId)

        let replyText = t('home.fallbackNotice', {
          defaultValue: '未配置大模型端点，当前通过本地知识库全量索引进行匹配检索。可在「设置」中配置 AI 服务以获得智能总结。',
        })
        if (kCards.length === 0 && matchedProjs.length === 0) {
          replyText += `\n\n${t('home.noResults', { defaultValue: '没有找到匹配的知识或项目。' })}`
        }

        setMessages(prev =>
          prev.map(m =>
            m.id === assistantMsgId
              ? {
                  ...m,
                  isStreaming: false,
                  content: replyText,
                  projectCards: matchedProjs,
                  knowledgeCards: kCards,
                  localFallback: true,
                }
              : m,
          ),
        )
      } catch (err) {
        if (cancelled) return
        setMessages(prev =>
          prev.map(m =>
            m.id === assistantMsgId
              ? {
                  ...m,
                  isStreaming: false,
                  content: `${t('common.failed', { defaultValue: '检索失败' })}: ${err instanceof Error ? err.message : String(err)}`,
                }
              : m,
          ),
        )
      } finally {
        // Only the owner clears the asking slot: when cancelled, Stop already
        // set asking=false and nulled the ref, and a replacement question may
        // own both — touching them here is the race this flag exists for.
        if (!cancelled) {
          setAsking(false)
          cancelStreamRef.current = null
        }
      }
    }
  }

  // --- 提交 -------------------------------------------------------------------

  const handleSubmit = () => {
    const text = input.trim()
    if (!text) return
    void handleAsk(text)
  }

  // A human vote on the answer. Only the recorded citations are sent: the
  // backend retunes evidence ranking from them, so a "not helpful" on an
  // answer demotes the sources it actually used, not the whole knowledge base.
  const handleFeedback = async (msg: DialogueMessage, vote: -1 | 1) => {
    if (msg.feedback === vote) return
    const refs = (msg.evidence?.items ?? []).slice(0, 8).map(it => `${it.type}:${it.id}`)
    try {
      await recordAnswerFeedback(msg.question ?? '', msg.content, vote, refs)
      setMessages(prev => prev.map(m => (m.id === msg.id ? { ...m, feedback: vote } : m)))
      onToast({
        kind: 'success',
        title: t('home.feedbackSaved', { defaultValue: '已记录反馈，后续检索会据此调整' }),
      })
    } catch {
      onToast({ kind: 'error', title: t('home.feedbackFailed', { defaultValue: '反馈记录失败' }) })
    }
  }

  // Copy reply content to clipboard
  const handleCopy = async (content: string) => {
    try {
      await navigator.clipboard.writeText(content)
      onToast({
        kind: 'success',
        title: t('home.replyCopied', { defaultValue: '回复已复制到剪贴板' }),
      })
    } catch {
      onToast({ kind: 'error', title: t('common.failed', { defaultValue: '复制失败' }) })
    }
  }

  // Save reply as a knowledge note
  const handleSaveAsNote = async (msg: DialogueMessage) => {
    const targetPid =
      msg.scopeProjectId && msg.scopeProjectId > 0
        ? msg.scopeProjectId
        : (msg.projectCards && msg.projectCards[0]?.id) || projects[0]?.id

    if (!targetPid) {
      onToast({ kind: 'error', title: t('knowledge.noProjectsMsg', { defaultValue: '未找到可用项目，请先添加项目' }) })
      return
    }

    try {
      const titleLine = msg.content.split('\n')[0].replace(/[#*`_]/g, '').trim().slice(0, 60) || t('home.conversationTitle')
      await createNoteWithMeta(targetPid, msg.content, {
        title: titleLine,
        kind: 'knowledge',
        source: 'ai',
      })
      onToast({
        kind: 'success',
        title: t('home.noteSaved', { defaultValue: '已成功存为知识笔记' }),
      })
    } catch (err) {
      onToast({
        kind: 'error',
        title: t('fab.saveFailed', { defaultValue: '保存失败' }),
        message: err instanceof Error ? err.message : undefined,
      })
    }
  }

  // File reply as wiki page with citations intact
  const handleFileAsPage = async (msg: DialogueMessage) => {
    const targetPid =
      msg.scopeProjectId && msg.scopeProjectId > 0
        ? msg.scopeProjectId
        : (msg.projectCards && msg.projectCards[0]?.id) || projects[0]?.id

    if (!targetPid || !msg.evidence) return

    try {
      const citedRefs = (msg.evidence.items || []).map(it => it.ref)
      const titleLine = msg.content.split('\n')[0].replace(/[#*`_]/g, '').trim().slice(0, 40) || t('home.qaTitle')
      const pageId = await fileAnswerAsPage(targetPid, titleLine, msg.content, msg.evidence, citedRefs)
      onToast({
        kind: 'success',
        title: t('ai.pageSaved', { defaultValue: '已归档为待审核页面' }),
        message: t('ai.pageSavedDetail', { id: pageId, refs: citedRefs.length }),
      })
      // AI-filed pages land in the review queue (ADR-0015), not the approved
      // wiki view — take the author straight to the row they just created so
      // "no reaction" is never the impression.
      navigate(filedPageHref(pageId))
    } catch (err) {
      onToast({
        kind: 'error',
        title: t('ai.pageSaveFailed', { defaultValue: '归档失败' }),
        message: err instanceof Error ? err.message : undefined,
      })
    }
  }

  // Navigate to knowledge item detail
  const handleOpenKnowledge = (item: EvidenceItem) => {
    navigate(knowledgeHref(item, projects[0]?.id || 0))
  }

  const promptSuggestions = [
    { text: t('home.prompt1', { defaultValue: '梳理当前所有项目的核心架构与依赖' }), icon: 'lightbulb' as const },
    { text: t('home.prompt2', { defaultValue: '最近有哪些会话交接记录与重点事项？' }), icon: 'refresh' as const },
    { text: t('home.prompt3', { defaultValue: '知识库中有哪些高频架构参考与最佳实践？' }), icon: 'file-text' as const },
    { text: t('home.prompt4', { defaultValue: '当前有哪些待处理的关键待办任务？' }), icon: 'check' as const },
  ]

  // 热门项目：排序用 7 天窗口的个人新增（单日 my_added 在没有个人提交的日子会
  // 全是 0，排序会悄悄退化成字母序），但**不显示数字**——项目数、仓库数、
  // 新增行数只有仪表盘一处权威（ADR-0038 决策 5）。
  const hotProjects = useMemo(() => {
    return [...projects]
      .sort((a, b) =>
        b.my_added_7d - a.my_added_7d ||
        Number(b.is_starred) - Number(a.is_starred) ||
        b.repo_count - a.repo_count ||
        a.name.localeCompare(b.name))
      .slice(0, 6)
  }, [projects])

  const hotTags = useMemo(() => tags.slice(0, 12), [tags])

  const idle = messages.length === 0
  const busy = asking

  // One computation, two readers: the hint below and the request in handleAsk.
  const historyTurns = useMemo(
    () => askHistoryFromDialogue(messages, scopeProjectId),
    [messages, scopeProjectId],
  )

  // The composer says whether the next question CONTINUES this conversation.
  // The panel has always kept the feed on screen, so "the answer knows what I
  // asked before" was an assumption the reader could not check — and after
  // 清空 it was false. One word in the placeholder states it, and the same
  // rule decides the payload (askHistoryFromDialogue), so the wording cannot
  // promise context the request does not carry.
  const continues = historyTurns.length > 0
  const composerPlaceholder = continues
    ? t('home.followUpPlaceholder', { defaultValue: '继续追问…' })
    : t('home.askPlaceholder', { defaultValue: '问点什么…' })

  // One shortcut hint, one place. "Enter 发送 / Shift+Enter 换行" used to appear
  // twice (inside the placeholder AND as a footer chip) while the footer's
  // left side repeated the welcome line's explanation of the two modes — three
  // copies of what the mode switch and the placeholder already say. What is
  // left: the placeholder states the task, the footer states the keys, and the
  // footer's left side speaks only when there is something to warn about.
  //
  // The skill entry point is NOT here: it lives inside the input box, next to
  // the send button (see skillPicker below). A skill list printed in the
  // footer read as static text, so an installed package looked unusable.
  const inputFooter = (
    <>
      <span className={s.footerLeft}>
        {configured === false ? (
          <span className={s.fallbackNotice}>
            <Icon name="warning" size={13} />
            <span>
              {t('home.fallbackHint', { defaultValue: '未配置 AI 端点，当前使用本地索引检索。' })}{' '}
              <button type="button" className={s.settingsLink} onClick={onGoToSettings}>
                {t('home.goToSettings', { defaultValue: '前往设置' })}
              </button>
            </span>
          </span>
        ) : input.length > 0 ? (
          <span className={s.inputCount}>
            {t('home.draftChars', { chars: input.length, defaultValue: `${input.length} 字` })}
          </span>
        ) : null}
      </span>
      <span className={s.keyHint}>
        {t('home.enterToSend', { defaultValue: 'Enter 发送 · Shift+Enter 换行' })}
      </span>
    </>
  )

  // The skill entry point, inside the input box. It renders nothing when no
  // package is enabled, so the composer stays clean for users who never
  // installed one.
  const skillPicker = (
    <SkillPicker
      skills={skills}
      value={selectedSkill}
      onChange={setSelectedSkill}
      onManage={() => navigate('/settings?tab=skills')}
    />
  )

  return (
    <div className={`${s.console} ${idle ? s.consoleIdle : s.consoleActive}`}>
      {/* Status strip, not a title block: the top bar already prints the page's
          name (navEntries' titleKey → home.consoleTitle), so a heading here
          would be the same words twice within 60px, and the first screen would
          owe its height to a label the reader just read. What stays is the one
          thing the bar cannot say: which engine is answering. */}
      <div className={s.consoleHeader}>
        <div className={s.headerLeft}>
          {configured !== null && (
            <span className={s.statusChip} data-state={configured ? 'ai' : 'local'}>
              {configured
                ? t('home.statusAi', { defaultValue: 'AI 已连接' })
                : t('home.statusLocal', { defaultValue: '本地检索' })}
            </span>
          )}
        </div>

        <div className={s.headerRight}>
          <select
            className={s.scopeSelect}
            value={scopeProjectId}
            onChange={e => {
              const next = Number(e.target.value)
              setScopeProjectId(next)
              saveScope(next)
            }}
            aria-label={t('home.scopeSelectLabel', { defaultValue: '检索范围' })}
          >
            <option value={0}>{t('home.scopeAll', { defaultValue: '全库知识与全部项目' })}</option>
            {projects.map(p => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>

          {messages.length > 0 && (
            <button
              type="button"
              className={s.clearBtn}
              onClick={handleClear}
              title={t('home.clearChat', { defaultValue: '清空对话' })}
            >
              <Icon name="refresh" size={13} />
              <span>{t('home.clearChat', { defaultValue: '清空' })}</span>
            </button>
          )}
        </div>
      </div>

      <div className={s.consoleBody}>
        {idle ? (
          <div className={s.idleStage}>
            <div className={s.idleIntro}>
              <div className={s.welcomeIconArea}>
                <Icon name="lightbulb" size={26} />
              </div>
              <h1 className={s.welcomeTitle}>
                {t('home.welcomeTitle', { defaultValue: '有什么关于项目与知识库的问题？' })}
              </h1>
              <p className={s.welcomeDesc}>
                {t('home.welcomeDesc', {
                  defaultValue:
                    '问出带出处的答案：知识库、项目架构与会话交接记录都在检索范围内。要命中列表，去知识库搜索。',
                })}
              </p>
            </div>

            <ConsoleInput
              variant="hero"
              value={input}
              placeholder={composerPlaceholder}
              busy={busy}
              stoppable={false}
              textareaRef={textareaRef}
              onChange={setInput}
              onSubmit={handleSubmit}
              onStop={handleStop}
              footer={inputFooter}
              tools={skillPicker}
            />

            {/* Three sources, one place. Hot projects and hot tags used to live
                on the search page's idle state, the quick prompts on the chat
                card's empty state — three copies of "what to do next". */}
            <div className={s.recoArea}>
              <h2 className={s.recoTitle}>{t('home.recoTitle', { defaultValue: '从这些开始' })}</h2>
              <div className={s.recoGrid}>
                <section className={s.recoBlock}>
                  <h3 className={s.recoBlockTitle}>
                    {t('home.recoQuickPrompts', { defaultValue: '快捷提问' })}
                  </h3>
                  <div className={s.promptList}>
                    {promptSuggestions.map((item, idx) => (
                      <button
                        key={idx}
                        type="button"
                        className={s.promptCard}
                        onClick={() => void handleAsk(item.text)}
                      >
                        <Icon name={item.icon} size={14} className={s.promptIcon} />
                        <span className={s.promptText}>{item.text}</span>
                      </button>
                    ))}
                  </div>
                </section>

                <section className={s.recoBlock}>
                  <h3 className={s.recoBlockTitle}>
                    {t('search:hotProjects', { defaultValue: '热门项目' })}
                  </h3>
                  <div className={s.chipList}>
                    {hotProjects.map(p => (
                      <button
                        key={p.id}
                        type="button"
                        className={s.chip}
                        onClick={() => navigate(`/project/${p.id}`)}
                      >
                        {p.is_starred && <Icon name="star" size={11} filled={true} />}
                        {p.name}
                      </button>
                    ))}
                    {hotProjects.length === 0 && (
                      <span className={s.recoEmpty}>
                        {t('search:noHotProjects', { defaultValue: '还没有项目数据——先在设置里配置扫描目录' })}
                      </span>
                    )}
                  </div>
                </section>

                <section className={s.recoBlock}>
                  <h3 className={s.recoBlockTitle}>
                    {t('search:hotTags', { defaultValue: '热门标签' })}
                  </h3>
                  <div className={s.chipList}>
                    {hotTags.map(tag => (
                      <button
                        key={tag}
                        type="button"
                        className={s.chip}
                        onClick={() => navigate(`/knowledge?q=${encodeURIComponent(tag)}`)}
                      >
                        #{tag}
                      </button>
                    ))}
                    {hotTags.length === 0 && (
                      <span className={s.recoEmpty}>
                        {t('search:noHotTags', { defaultValue: '笔记里还没有标签' })}
                      </span>
                    )}
                  </div>
                </section>
              </div>
            </div>
          </div>
        ) : (
          <>
            <div className={s.stream} ref={streamRef}>
              {messages.map(msg => (
                <div
                  key={msg.id}
                  className={`${s.msgRow} ${msg.role === 'user' ? s.msgRowUser : ''}`}
                >
                  <div
                    className={`${s.msgAvatar} ${
                      msg.role === 'user' ? s.avatarUser : s.avatarAi
                    }`}
                  >
                    {/* "AI" rather than the brand mark: the mark belongs to the app
                        (navbar), not to every speaker in the transcript. Repeating
                        it here made one page carry the logo three times, and at
                        16px the card's hairline frame is sub-pixel anyway. Text
                        also mirrors the user's own "Me" badge. */}
                    {msg.role === 'user' ? 'Me' : 'AI'}
                  </div>

                  <div className={s.msgBody}>
                    <div className={s.msgMeta}>
                      <span>
                        {msg.role === 'user' ? 'You' : 'Cinder AI'}
                      </span>
                      <span>·</span>
                      <span>{msg.timestamp}</span>
                      {msg.scopeProjectName && (
                        <span className={s.scopeBadge}>
                          {t('home.scopeProject', { name: msg.scopeProjectName, defaultValue: msg.scopeProjectName })}
                        </span>
                      )}
                    </div>

                    {msg.role === 'user' ? (
                      <div className={s.bubbleUser}>{msg.content}</div>
                    ) : (
                      <div className={s.bubbleAssistant}>
                        {!msg.isStreaming && msg.content && <AnswerHead msg={msg} />}
                        {msg.steps && msg.steps.length > 0 && <ToolSteps steps={msg.steps} />}
                        {/* Markdown Answer, typing indicator, or an explicit
                            empty-reply notice. A finished stream with no text
                            must NOT keep the dots spinning — that is what made
                            a silent backend failure look like a hang. */}
                        {msg.content ? (
                          <AssistantAnswerBody
                            content={msg.content}
                            warningTitle={t('home.warningTitle')}
                          />
                        ) : msg.isStreaming ? (
                          <>
                            <div className={s.typingIndicator}>
                              <span className={s.typingDot} />
                              <span className={s.typingDot} />
                              <span className={s.typingDot} />
                              <span className={s.typingElapsed}>
                                {askSignal
                                  ? t('home.answerGenerating')
                                  : askElapsed >= SLOW_ASK_SECONDS
                                    ? t('home.askSlowNotice')
                                    : askElapsed >= 3
                                      ? t('home.askWaitingModel')
                                      : t('home.askPreparing')}
                                {askElapsed > 0 && ` · ${askElapsed}s`}
                              </span>
                            </div>
                            {!askSignal && askElapsed >= SLOW_ASK_SECONDS && (
                              <div className={s.slowAskHint} role="status">
                                <span>{t('home.slowAskHint')}</span>{' '}
                                <button type="button" className={s.settingsLink} onClick={onGoToSettings}>
                                  {t('home.adjustModel')}
                                </button>
                              </div>
                            )}
                          </>
                        ) : (
                          <div className={s.emptyReplyNotice}>
                            {t('home.emptyReply', { defaultValue: '（无回复内容）' })}
                          </div>
                        )}

                        {msg.artifacts && !msg.isStreaming && <ArtifactsList artifacts={msg.artifacts} />}

                        {msg.localFallback && (
                          <span className={s.localBadge}>
                            {t('home.localMatchNotice', { defaultValue: '这是关键词匹配，不是答案' })}
                          </span>
                        )}

                        {msg.truncated && !msg.isStreaming && (
                          <div className={s.truncatedNotice} role="status">
                            <span>{t('home.truncatedNotice', { defaultValue: '回答因长度上限被截断' })}</span>
                            <button type="button" onClick={() => handleContinue(msg)} disabled={asking}>
                              {t('home.continueAnswer', { defaultValue: '继续生成' })}
                            </button>
                          </div>
                        )}

                        {msg.errorMessage && !msg.isStreaming && (
                          <div className={s.truncatedNotice} role="alert">
                            <span>{t('home.askInterrupted', { error: msg.errorMessage })}</span>
                            {msg.question && (
                              <button
                                type="button"
                                onClick={() => void handleAsk(msg.question)}
                                disabled={asking}
                              >
                                {t('home.retryAsk')}
                              </button>
                            )}
                            <button type="button" className={s.settingsLink} onClick={onGoToSettings}>
                              {t('home.adjustModel')}
                            </button>
                          </div>
                        )}

                        {msg.failed && !msg.errorMessage && !msg.isStreaming && (
                          <div className={s.truncatedNotice} role="alert">
                            <span>{t('home.adjustModelHint')}</span>
                            <button type="button" className={s.settingsLink} onClick={onGoToSettings}>
                              {t('home.adjustModel')}
                            </button>
                          </div>
                        )}

                        <AssistantReferences
                          projectCards={msg.projectCards ?? []}
                          knowledgeCards={msg.knowledgeCards ?? []}
                          onOpenProject={p => navigate(`/project/${p.id}`)}
                          onOpenKnowledge={handleOpenKnowledge}
                        />

                        {/* Reply Actions */}
                        {!msg.isStreaming && msg.content && (
                          <div className={s.msgActions}>
                            {!msg.localFallback && (
                              <>
                                <button
                                  type="button"
                                  className={`${s.actionBtn} ${msg.feedback === 1 ? s.feedbackActive : ''}`}
                                  aria-pressed={msg.feedback === 1}
                                  aria-label={t('home.feedbackUp', { defaultValue: '有帮助' })}
                                  title={t('home.feedbackUp', { defaultValue: '有帮助' })}
                                  onClick={() => void handleFeedback(msg, 1)}
                                >
                                  <Icon name="check" size={12} />
                                  <span>{t('home.feedbackUp', { defaultValue: '有帮助' })}</span>
                                </button>
                                <button
                                  type="button"
                                  className={`${s.actionBtn} ${msg.feedback === -1 ? s.feedbackActive : ''}`}
                                  aria-pressed={msg.feedback === -1}
                                  aria-label={t('home.feedbackDown', { defaultValue: '没帮助' })}
                                  title={t('home.feedbackDown', { defaultValue: '没帮助' })}
                                  onClick={() => void handleFeedback(msg, -1)}
                                >
                                  <Icon name="close" size={12} />
                                  <span>{t('home.feedbackDown', { defaultValue: '没帮助' })}</span>
                                </button>
                              </>
                            )}
                            <button
                              type="button"
                              className={s.actionBtn}
                              onClick={() => void handleCopy(msg.content)}
                            >
                              <Icon name="check" size={12} />
                              <span>{t('home.copyReply', { defaultValue: '复制' })}</span>
                            </button>
                            <button
                              type="button"
                              className={s.actionBtn}
                              onClick={() => void handleSaveAsNote(msg)}
                            >
                              <Icon name="plus" size={12} />
                              <span>{t('home.saveAsNote', { defaultValue: '存为笔记' })}</span>
                            </button>
                            {msg.evidence && (msg.evidence.items || []).length > 0 && (
                              <button
                                type="button"
                                className={s.actionBtn}
                                title={t('home.saveAsPageTip', { defaultValue: '归档为带引用的知识页，进入待审核队列' })}
                                onClick={() => void handleFileAsPage(msg)}
                              >
                                <Icon name="file-text" size={12} />
                                <span>{t('home.saveAsPage', { defaultValue: '存为知识页' })}</span>
                              </button>
                            )}
                          </div>
                        )}
                      </div>
                    )}
                  </div>
                </div>
              ))}
            </div>

            <ConsoleInput
              variant="docked"
              value={input}
              placeholder={composerPlaceholder}
              busy={busy}
              stoppable={asking}
              textareaRef={textareaRef}
              onChange={setInput}
              onSubmit={handleSubmit}
              onStop={handleStop}
              footer={inputFooter}
              tools={skillPicker}
            />
          </>
        )}
      </div>
    </div>
  )
}

/**
 * The answer body is its own component because the async renderer needs a
 * stable hook owner per message — a hook cannot be called inside messages.map.
 * The debounce keeps a streaming answer from re-parsing on every token; the
 * sync fallback still shows the latest text immediately while it settles.
 */
export function AssistantAnswerBody({ content, warningTitle }: { content: string; warningTitle: string }) {
  const { t } = useTranslation()
  // The model often thinks before it answers, and a gateway that does not
  // separate reasoning_content leaves those notes in content. They are the
  // model's working, not the answer: fold them behind one row above it, the
  // shape CodeBuddy and the IDE panes show. The answer is rendered exactly as
  // before once the notes are split out.
  const { thoughts, body } = splitThinking(content)
  const html = useRenderedMarkdown(normalizeAnswerMarkdown(body, warningTitle), 120)
  return (
    <>
      {thoughts.length > 0 && (
        <details className="think-block">
          <summary>{t('common.thinking', { defaultValue: 'Thinking' })}</summary>
          <div
            className="think-body markdown-body"
            dangerouslySetInnerHTML={{ __html: thoughts.map((thought) => renderMarkdown(thought)).join('') }}
          />
        </details>
      )}
      <div
        className={`${s.markdownText} markdown-body`}
        dangerouslySetInnerHTML={{ __html: html }}
      />
    </>
  )
}

// --- 产物文件 -----------------------------------------------------------------

/**
 * Files the model generated during the ask — skill workspace files and review
 * report directories (ADR-0098). They render under the answer so a long task's
 * deliverables stay visible even when the reply only summarizes them.
 */
export function ArtifactsList({ artifacts }: { artifacts: SkillArtifact[] }) {
  const { t } = useTranslation()
  if (artifacts.length === 0) return null
  return (
    <div className={s.artifacts} role="group" aria-label={t('home.artifactsTitle')}>
      <div className={s.artifactsTitle}>{t('home.artifactsTitle')}</div>
      <ul className={s.artifactsList}>
        {artifacts.map((a, i) => (
          <li key={`${a.kind}-${a.dir ?? ''}-${a.path ?? ''}-${i}`} className={s.artifactRow}>
            <Icon name="file-text" size={12} />
            {a.kind === 'report' ? (
              <span className={s.artifactBody}>
                <strong>{t('home.artifactReport')}</strong>
                {a.dir && <code className={s.artifactPath}>{a.dir}</code>}
                {a.files && a.files.length > 0 && (
                  <span className={s.artifactFiles}>{a.files.join(' · ')}</span>
                )}
              </span>
            ) : (
              <span className={s.artifactBody}>
                <strong>{a.path ?? a.skill}</strong>
                {a.dir && <code className={s.artifactPath}>{a.dir}</code>}
              </span>
            )}
          </li>
        ))}
      </ul>
    </div>
  )
}

// --- 过程行 -------------------------------------------------------------------

/**
 * One folded row per tool call the ask performed — the shape DSH renders as
 * 「执行了命令」: collapsed by default, the row names the tool and the one
 * argument that matters, and opening it shows the raw arguments and the
 * result. The work used to be invisible (each tool round silently cleared the
 * body), which read as a pause; now it reads as what it was.
 */
export function ToolSteps({ steps }: { steps: ToolStep[] }) {
  const { t } = useTranslation()
  return (
    <div className={s.toolSteps}>
      {steps.map(step => {
        const label = TOOL_NAME_KEYS[step.name]
          ? t(TOOL_NAME_KEYS[step.name])
          : t('ai.toolStepUnknown', { defaultValue: '调用工具' })
        const summary = toolStepSummary(step.name, step.args)
        return (
          <details key={step.id} className={s.toolStep}>
            <summary className={s.toolStepRow}>
              <Icon name="arrow-down" size={12} className={s.toolStepChevron} />
              <Icon name={toolStepIcon(step.name)} size={12} className={s.toolStepGlyph} />
              <span className={s.toolStepName}>{label}</span>
              {summary && <span className={s.toolStepSummaryText}>· {summary}</span>}
              {step.status === 'running' && (
                <span className={s.toolStepChip}>
                  {t('ai.toolCalling.calling', { defaultValue: '调用中…' })}
                </span>
              )}
              {step.status === 'error' && (
                <span className={`${s.toolStepChip} ${s.toolStepChipError}`}>
                  {t('ai.toolStepError', { defaultValue: '出错' })}
                </span>
              )}
            </summary>
            <div className={s.toolStepBody}>
              {step.args && (
                <>
                  <div className={s.toolStepCap}>{t('ai.toolStepArgs', { defaultValue: '参数' })}</div>
                  <pre>{prettyJSON(step.args) ?? step.args}</pre>
                </>
              )}
              {step.result && (
                <>
                  <div className={s.toolStepCap}>{t('ai.toolStepResult', { defaultValue: '结果' })}</div>
                  <pre>{prettyJSON(step.result) ?? step.result}</pre>
                </>
              )}
            </div>
          </details>
        )
      })}
    </div>
  )
}

/** Tool name → i18n key. Anything unlisted falls back to 调用工具. */
const TOOL_NAME_KEYS: Record<string, string> = {
  query_daily_stats: 'ai.toolNameQueryDailyStats',
  list_projects: 'ai.toolNameListProjects',
  get_project_stats: 'ai.toolNameProjectStats',
  query_project_stats: 'ai.toolNameProjectStats',
  search_notes: 'ai.toolNameSearchNotes',
  get_recent_commits: 'ai.toolNameRecentCommits',
  get_heatmap: 'ai.toolNameHeatmap',
  get_project_overview: 'ai.toolNameProjectOverview',
  grep_code: 'ai.toolNameGrepCode',
  read_source_file: 'ai.toolNameReadFile',
  list_repo_files: 'ai.toolNameListFiles',
  skill_list_files: 'ai.toolNameSkillListFiles',
  skill_read_file: 'ai.toolNameSkillReadFile',
  skill_run_script: 'ai.toolNameSkillRunScript',
  skill_prepare_plan: 'ai.toolNameSkillPreparePlan',
  skill_write_file: 'ai.toolNameSkillWriteFile',
  skill_read_workspace_file: 'ai.toolNameSkillReadWorkspaceFile',
  skill_list_workspace_files: 'ai.toolNameSkillListWorkspaceFiles',
  skill_write_report: 'ai.toolNameSkillWriteReport',
}

function toolStepIcon(name: string): 'search' | 'file-text' | 'grid' | 'zap' {
  if (name === 'grep_code' || name === 'search_notes') return 'search'
  if (name === 'read_source_file' || name === 'list_repo_files' || name.startsWith('skill_')) return 'file-text'
  if (name === 'list_projects') return 'grid'
  return 'zap'
}

/**
 * The row's summary: the one argument that names what this call looked at
 * (the pattern, the file, the query, the date). Only file paths collapse to
 * their last segment — a pattern or query containing `/` (e.g. `api/v1/.*`)
 * must stay intact, or the row would summarise `.*` and lose the meaning.
 */
export function toolStepSummary(name: string, args?: string): string {
  if (!args) return ''
  let parsed: Record<string, unknown>
  try {
    parsed = JSON.parse(args) as Record<string, unknown>
  } catch {
    return ''
  }
  if (!parsed || typeof parsed !== 'object') return ''
  const preferred =
    name === 'grep_code'
      ? ['pattern', 'file_glob']
      : name === 'read_source_file'
        ? ['file_path']
        : name === 'search_notes'
          ? ['query']
          : name === 'list_repo_files'
            ? ['dir']
            : name === 'skill_write_file' || name === 'skill_read_workspace_file'
              ? ['path']
              : name === 'skill_prepare_plan'
                ? ['project', 'workbook']
                : name === 'query_daily_stats'
                  ? ['date']
                  : ['date', 'query', 'pattern', 'file_path', 'path']
  const keys = [...preferred, ...Object.keys(parsed).filter(k => !STEP_NOISY_KEYS.has(k)), ...STEP_NOISY_KEYS]
  for (const key of keys) {
    const value = parsed[key]
    if (typeof value === 'string' && value.trim()) {
      const text = value.trim()
      return STEP_TAIL_KEYS.has(key) ? shortenStepPath(text) : truncateStepValue(text)
    }
    if (typeof value === 'number') return String(value)
  }
  return ''
}

/** Keys that name a single file: shorten to the basename in the row. */
const STEP_TAIL_KEYS = new Set(['file_path', 'path'])
/** Low-information keys declined while a more meaningful key exists. */
const STEP_NOISY_KEYS = new Set(['repo_path', 'cwd'])

function shortenStepPath(value: string): string {
  const tail = value.split(/[\\/]/).filter(Boolean).pop() ?? value
  return truncateStepValue(tail)
}

function truncateStepValue(value: string): string {
  return value.length > 42 ? `${value.slice(0, 41)}…` : value
}

/** A failed call is the backend's error JSON with a message, not any `error` key. */
export function isToolStepError(result: unknown): boolean {
  try {
    const parsed: unknown = typeof result === 'string' ? JSON.parse(result) : result
    if (!parsed || typeof parsed !== 'object') return false
    const err = (parsed as Record<string, unknown>).error
    return typeof err === 'string' ? err.trim().length > 0 : Boolean(err)
  } catch {
    return false
  }
}

/** Pretty-print JSON for the expanded row; non-JSON text shows as-is. */
function prettyJSON(text: string): string | null {
  try {
    return JSON.stringify(JSON.parse(text), null, 2)
  } catch {
    return null
  }
}

/** The settled answer's masthead: what it is, and how much evidence it used. */
export function AnswerHead({ msg }: { msg: DialogueMessage }) {
  const { t } = useTranslation()
  const projects = msg.projectCards?.length ?? 0
  const knowledge = msg.knowledgeCards?.length ?? 0
  return (
    <div className={s.answerHead}>
      <span className={s.answerLabel}>
        <Icon name="bot" size={12} />
        {t('home.answerLabel', { defaultValue: '回答' })}
      </span>
      <span className={s.answerFacts}>
        {projects > 0 && (
          <span className={s.answerFact}>
            {t('home.answerFactProjects', { projects, defaultValue: `${projects} 项目` })}
          </span>
        )}
        {knowledge > 0 && (
          <span className={s.answerFact}>
            {t('home.answerFactKnowledge', { knowledge, defaultValue: `${knowledge} 知识` })}
          </span>
        )}
        <span className={s.answerFact}>
          {t('home.answerFactChars', { chars: msg.content.length, defaultValue: `${msg.content.length} 字` })}
        </span>
      </span>
    </div>
  )
}

// --- 搜模式的结果 -------------------------------------------------------------

export function AssistantReferences({
  projectCards,
  knowledgeCards,
  onOpenProject,
  onOpenKnowledge,
}: {
  projectCards: Project[]
  knowledgeCards: EvidenceItem[]
  onOpenProject: (project: Project) => void
  onOpenKnowledge: (item: EvidenceItem) => void
}) {
  const { t } = useTranslation()
  const count = projectCards.length + knowledgeCards.length
  if (count === 0) return null

  return (
    <details className={s.references}>
      <summary className={s.referencesSummary}>
        <Icon name="layers" size={14} />
        <span>{t('home.references', { count, defaultValue: `引用与相关项目 (${count})` })}</span>
        {projectCards.length > 0 && (
          <span className={s.refPill}>
            {t('home.answerFactProjects', { projects: projectCards.length, defaultValue: `${projectCards.length} 项目` })}
          </span>
        )}
        {knowledgeCards.length > 0 && (
          <span className={s.refPill}>
            {t('home.answerFactKnowledge', {
              knowledge: knowledgeCards.length,
              defaultValue: `${knowledgeCards.length} 知识`,
            })}
          </span>
        )}
        <Icon name="arrow-down" size={14} className={s.referencesChevron} />
      </summary>
      <div className={s.referencesBody}>
        {projectCards.length > 0 && (
          <div className={s.cardGroup}>
            {knowledgeCards.length > 0 && (
              <div className={s.cardSectionHeader}>
                <Icon name="grid" size={14} />
                <span>{t('home.relatedProjects', { count: projectCards.length, defaultValue: `涉及项目卡片 (${projectCards.length})` })}</span>
              </div>
            )}
            <div className={s.projectCardsGrid}>
              {projectCards.map(p => (
                <div
                  key={p.id}
                  className={s.projectCard}
                  onClick={() => onOpenProject(p)}
                  role="button"
                  tabIndex={0}
                  onKeyDown={e => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault()
                      onOpenProject(p)
                    }
                  }}
                >
                  <div className={s.projectCardTop}>
                    <span className={s.projectName}>
                      <Icon name="file-text" size={14} />
                      {p.name}
                    </span>
                    {p.repo_count > 0 && (
                      <span className={s.projectRepoBadge}>
                        {p.repo_count} repos
                      </span>
                    )}
                  </div>
                  <div className={s.projectPath} title={p.root_path}>
                    {p.root_path}
                  </div>
                  <div className={s.projectCardBottom}>
                    <span className={s.projectActivity}>
                      {p.my_added > 0 ? `+${p.my_added} lines` : 'active'}
                    </span>
                    <span className={s.cardActionLink}>
                      {t('home.viewProjectDetail', { defaultValue: '进入项目详情' })} →
                    </span>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}

        {knowledgeCards.length > 0 && (
          <div className={s.cardGroup}>
            {projectCards.length > 0 && (
              <div className={s.cardSectionHeader}>
                <Icon name="file-text" size={14} />
                <span>{t('home.citedKnowledge', { count: knowledgeCards.length, defaultValue: `引用知识卡片 (${knowledgeCards.length})` })}</span>
              </div>
            )}
            <div className={s.knowledgeCardsGrid}>
              {knowledgeCards.map(item => (
                <div
                  key={`${item.ref || item.id}-${item.id}`}
                  className={s.knowledgeCard}
                  onClick={() => onOpenKnowledge(item)}
                  role="button"
                  tabIndex={0}
                  onKeyDown={e => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault()
                      onOpenKnowledge(item)
                    }
                  }}
                >
                  <div className={s.knowledgeCardHead}>
                    {item.ref && <span className={s.refBadge}>[{item.ref}]</span>}
                    <span className={s.kindBadge}>
                      {item.type === 'page'
                        ? item.kind || 'Wiki'
                        : item.type === 'todo'
                          ? t('search:groupTodos', { defaultValue: '待办' })
                          : t('dashboard.noteType', { defaultValue: '知识笔记' })}
                    </span>
                    {item.source_path && (
                      <span className={s.sourceBadge} title={t('home.recallSource', { source: item.source_path })}>
                        {item.source_path === 'graph'
                          ? t('home.sourceGraph')
                          : item.source_path === 'semantic'
                            ? t('home.sourceSemantic')
                            : item.source_path === 'fact'
                              ? t('home.sourceFact')
                              : t('home.sourceFts')}
                      </span>
                    )}
                    {item.project_name && (
                      <span className={s.projectBadge} title={item.project_name}>
                        {item.project_name}
                      </span>
                    )}
                  </div>
                  <div className={s.knowledgeTitle} title={item.title}>
                    {item.title}
                  </div>
                  {item.snippet && (
                    <div className={s.knowledgeSnippet} title={item.snippet}>
                      {item.snippet}
                    </div>
                  )}
                  <div className={s.cardActionLink}>
                    {t('home.viewKnowledgeDetail', { defaultValue: '查看知识详情' })} →
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}
      </div>
    </details>
  )
}
