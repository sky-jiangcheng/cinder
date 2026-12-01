// The local conversation history: what the panel keeps between editor sessions.
//
// It is a file, not a service call. A history list is per-user, small and read
// on demand — going through the MCP channel would mean an answer-shaped tool
// that never answers anything, and the panel must be able to open an old
// conversation while the AI endpoint is down.
//
// One JSON array, newest first, capped at LIMIT. A corrupt entry is skipped
// rather than losing the whole file: an unreadable entry is one lost
// conversation, an unreadable file is all of them.
//
// The store is the JetBrains plugin's ChatHistory.kt with the same rules and
// the same file shape (a VS Code user and an IDEA user keep their own file,
// but nothing else differs). It never imports `vscode`: the path comes from
// the caller, so the whole store is testable without an editor.
//
// The same file owns the other history rule: how much of a conversation
// travels with the next question (askHistory), so the panel that lists the
// turns and the request that continues them cannot disagree about which ones
// count.
import { randomUUID } from "node:crypto";
import { mkdir, readFile, rename, writeFile } from "node:fs/promises";
import { dirname } from "node:path";
import type { SavedConversation, Turn } from "./chatTypes.js";

export class ChatHistoryStore {
  /** Older conversations are dropped; this is a history, not an archive. */
  static readonly LIMIT = 50;

  /** Writes run one at a time: two upserts must not interleave. */
  private queue: Promise<void> = Promise.resolve();

  constructor(private readonly file: string) {}

  /** Every saved conversation, newest first. */
  async all(): Promise<SavedConversation[]> {
    const list = await this.read();
    return list.sort((a, b) => b.updatedAt - a.updatedAt);
  }

  /** Save one conversation, replacing the same id. */
  upsert(conversation: SavedConversation): Promise<void> {
    return this.enqueue(async () => {
      if (!conversation.id || !conversation.turns.length) return;
      const next = (await this.read()).filter((c) => c.id !== conversation.id);
      next.push(conversation);
      const kept = next.sort((a, b) => b.updatedAt - a.updatedAt).slice(0, ChatHistoryStore.LIMIT);
      await this.write(kept);
    });
  }

  /** Remove one conversation. */
  delete(id: string): Promise<void> {
    return this.enqueue(async () => {
      const next = (await this.read()).filter((c) => c.id !== id);
      await this.write(next);
    });
  }

  /** Remove every conversation. */
  clear(): Promise<void> {
    return this.enqueue(() => this.write([]));
  }

  private enqueue(job: () => Promise<void>): Promise<void> {
    const next = this.queue.then(job, job);
    // A failed write must not poison the queue: the next one still runs.
    this.queue = next.catch(() => undefined);
    return next;
  }

  private async read(): Promise<SavedConversation[]> {
    let text: string;
    try {
      text = await readFile(this.file, "utf8");
    } catch {
      return [];
    }
    if (!text.trim()) return [];
    let parsed: unknown;
    try {
      parsed = JSON.parse(text);
    } catch {
      return [];
    }
    if (!Array.isArray(parsed)) return [];
    return parsed.filter(isSavedConversation);
  }

  private async write(conversations: SavedConversation[]): Promise<void> {
    await mkdir(dirname(this.file), { recursive: true });
    // Write-then-rename: an editor killed mid-write cannot truncate the file.
    const tmp = `${this.file}.tmp`;
    await writeFile(tmp, JSON.stringify(conversations, null, 2), "utf8");
    try {
      await rename(tmp, this.file);
    } catch {
      await writeFile(this.file, JSON.stringify(conversations, null, 2), "utf8");
    }
  }
}

/** A fresh id; ordering comes from `updatedAt`, never from this string. */
export function newConversationId(): string {
  return `c-${randomUUID().replace(/-/g, "").slice(0, 8)}`;
}

/** The first question, flattened into a one-line title for the list. */
export function conversationTitle(question: string): string {
  return question.replace(/\s+/g, " ").trim().slice(0, 60) || "Untitled conversation";
}

/**
 * True when the search box should keep this conversation.
 *
 * The needle is matched against the title AND the turns: the question that
 * brought a conversation back is usually not the one in its title.
 */
export function conversationMatches(conversation: SavedConversation, needle: string): boolean {
  const text = needle.trim();
  if (!text) return true;
  const lower = text.toLowerCase();
  if (conversation.title.toLowerCase().includes(lower)) return true;
  return conversation.turns.some((turn) =>
    turn.query.toLowerCase().includes(lower) ||
    (turn.answer ?? "").toLowerCase().includes(lower) ||
    (turn.error ?? "").toLowerCase().includes(lower),
  );
}

/** What an entry must carry to be worth listing. */
function isSavedConversation(value: unknown): value is SavedConversation {
  const c = value as SavedConversation | null;
  return (
    !!c &&
    typeof c.id === "string" &&
    c.id.length > 0 &&
    typeof c.title === "string" &&
    typeof c.updatedAt === "number" &&
    Array.isArray(c.turns) &&
    c.turns.length > 0
  );
}

/**
 * How many earlier turns ride along with the next question.
 *
 * Eight is a prompt-budget decision, not a UI one: each turn carries a whole
 * answer that the model must read before it can answer the new question. The
 * server enforces the same ceiling and clips anything longer, so this only
 * decides what leaves the panel.
 */
export const ASK_HISTORY_TURNS = 8;

/**
 * The two refusal shapes `repotory_ask` returns as SUCCESSFUL tool text
 * (ADR-0033: a fallback must be labelled, so the label is the refusal's
 * signature). Storing either as an assistant message would file a match list
 * into the history as knowledge — and the other panel would then read it back
 * as a real answer (TODO 11.2). The zero-hit branch deliberately has NO "No AI
 * endpoint" prefix, which is why it is matched separately: a prefix check on one
 * alone would store it.
 */
const ASK_FALLBACK_PREFIXES = ["No AI endpoint is configured", "No results found for: "];

/** True when the ask tool answered with the labelled keyword fallback. */
export function isAskFallback(text: string): boolean {
  return ASK_FALLBACK_PREFIXES.some((prefix) => text.startsWith(prefix));
}

/** One earlier exchange as the ask tool takes it. */
export interface AskHistoryTurn {
  question: string;
  answer: string;
}

/**
 * The tail of a conversation, in the shape `repotory_ask` continues from.
 *
 * Only answered ASK turns: a notes/pages turn is a search result, not something
 * the model said, and an unanswered turn has no second half — sending it would
 * put two user messages in a row, which some providers reject and none should
 * have to guess about. The tail is taken, not the head: the recent turns are
 * what a follow-up refers to.
 */
export function askHistory(turns: readonly Turn[]): AskHistoryTurn[] {
  const answered = turns.filter(
    (turn) =>
      turn.mode === "ask" &&
      turn.state === "done" &&
      !turn.orphan &&
      (turn.answer ?? "").trim().length > 0 &&
      // A labelled refusal is not something the model said: resending it as an
      // assistant answer would teach the next request that a match list was a
      // conclusion (the same reason it is never written to a shared thread).
      !isAskFallback(turn.answer ?? ""),
  );
  return answered
    .slice(-ASK_HISTORY_TURNS)
    .map((turn) => ({ question: turn.query, answer: turn.answer ?? "" }));
}
