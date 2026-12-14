// The contract between the extension host and the chat-console webview.
//
// One file for the whole shape, so a renamed field cannot drift into a
// silently ignored message: the webview renders these, the host fills them,
// and both sides import the same types.
//
// ADR-0036 is the design source: the panel is a CONVERSATION, not a result
// list. A turn is one question and its answer; the turns stay in the feed, the
// old ones fold away, and the detail of an item opens IN PLACE inside the turn
// that produced it — there is no second pane.
//
// The data lives in the host, the FOLD STATE lives in the webview: a collapsed
// turn must stay collapsed while other turns arrive, which is exactly the
// Cline panel's known pain point (its collapse switches reset every time the
// panel is reopened).

/** Which knowledge face a turn talks to. Ask is the default (ADR-0036 decision 4). */
export type Mode = "ask" | "notes" | "pages";

/**
 * The panel's scope: which project it is locked to.
 *
 * `locked` is a DEFAULT, not a restriction — the chip opens and the panel goes
 * back to cross-project. `projectId` is 0 when the workspace resolves to no
 * project, and then there is nothing to lock to.
 */
export interface ScopeState {
  /** The project the workspace resolves to; 0 when it resolves to none. */
  projectId: number;
  /** The project's display name ("" when there is none). */
  projectName: string;
  /** The repository folder inside the project, when the workspace is in one. */
  repository: string;
  /** True when the panel filters to that project. */
  locked: boolean;
}

/**
 * One cited source of an `repotory_ask` answer.
 *
 * The MCP tool answers in TEXT (`[P1] page "Title" (id 42, project Foo)`), so
 * this is a parsed view of a text line, not a service type. It exists so the
 * reader can see what P1 is — a ref that means nothing is worse than no answer.
 */
export interface EvidenceSource {
  /** The bracketed ref the answer cites: "P1" (a page) or "N3" (a note). */
  ref: string;
  /** The id space the source lives in: "page" or "note". */
  type: string;
  /** The source's title. */
  title: string;
  /** The stable id within its own type. */
  id: number;
  /** The page slug (pages only). */
  slug?: string;
  /** The owning project's name. */
  project?: string;
}

/** One project as the editor's project dropdown needs it. */
export interface ProjectOption {
  id: number;
  name: string;
}


/** A fully-read item: the body of a note or of an approved knowledge page. */
export interface Detail {
  type: string;
  id: number;
  project_id: number;
  title: string;
  /** The full body for notes; the matched excerpt for todos (no row to read). */
  body: string;
  source: "note" | "wiki" | "snippet" | "error";
  updated_at?: string;
  tags?: string;
  /** The note's kind, so the editor can round-trip it (notes only). */
  kind?: string;
  /** The page kind of an approved knowledge page (concept / synthesis / entity). */
  pageKind?: string;
  /** The page slug, for an approved knowledge page. */
  slug?: string;
}

/** One search hit as a card in the feed. */
export interface HitCard {
  id: number;
  /** Which id space this hit belongs to — "note", "todo" or "wiki". */
  type: string;
  project_id: number;
  title: string;
  /** The matched excerpt. */
  snippet: string;
  /** The page kind of a knowledge page (concept / synthesis / entity). */
  pageKind?: string;
  /** The page's slug, shown next to its title. */
  slug?: string;
  /** The full body, once the card has been opened in place. */
  detail?: Detail;
}

/**
 * The parsed answer of `repotory_ask`.
 *
 * The tool answers in TEXT, so the source list has to be read back out of the
 * reply. `parsed` is the honest flag: when the source lines do not match the
 * contract, the whole text is shown VERBATIM instead of a half-list — a
 * swallowed source is worse than an unparsed one (ADR-0036).
 */
export interface AskAnswer {
  /** The reply without the source list; empty when the parse failed. */
  answer: string;
  /** The tool's raw text, always. */
  raw: string;
  /** The parsed sources; empty when the parse failed. */
  sources: EvidenceSource[];
  /** False when the source list could not be parsed — render `raw` verbatim. */
  parsed: boolean;
}

/** One question and everything it produced. */
export interface Turn {
  /** Host-assigned id; the webview uses it to address this turn. */
  id: string;
  mode: Mode;
  query: string;
  state: "pending" | "done" | "error";
  /**
   * The answer so far, while it is still streaming.
   *
   * Non-empty only while `state` is `pending`: the ask tool emits the reply
   * as it forms, and the panel paints it as it arrives instead of waiting for
   * the whole response. It is cleared when the turn settles, so a stored
   * turn never carries a half-answer.
   */
  answer?: string;
  /**
   * True when the answer must be shown VERBATIM: the source list could not be
   * parsed, and showing the raw text is the honest fallback (ADR-0036: a
   * broken parse must never swallow the sources).
   */
  verbatim?: boolean;
  /** The parsed sources (ask mode). */
  sources?: EvidenceSource[];
  /** The hit cards (notes / pages mode). */
  cards?: HitCard[];
  /**
   * One line about what the project lock filtered away — the honest cost of a
   * presentation-layer filter (ADR-0036 decision 2).
   */
  scopeNote?: string;
  /** The failure text, when the turn failed. */
  error?: string;
  /**
   * True when the reader stopped this turn.
   *
   * A cancelled ask is not a failure: the model was still working when the
   * reader chose to stop it, and labelling that as an error would blame the
   * endpoint for a decision the reader made. It settles as a turn that was
   * stopped, with whatever had streamed in.
   */
  cancelled?: boolean;
  /**
   * True when this turn IS an answer with no question in the thread: an
   * assistant message whose `replyTo` names a user message that is not in
   * this history (a third-party writer, or a question deleted out from under
   * its answer). The panel labels it instead of inventing a question for it
   * (ADR-0061 / TODO 11.3, conformance rule pairing.orphan_reply).
   */
  orphan?: boolean;
}

/**
 * One conversation as it is stored between editor sessions.
 *
 * Card bodies are dropped on save — they are fetched again when a card is
 * opened, and a note body frozen at save time would go stale without saying
 * so. A turn still in flight is not stored: it has no answer to come back to.
 */
export interface SavedConversation {
  id: string;
  title: string;
  /** Epoch milliseconds of the last question; the list is sorted by it. */
  updatedAt: number;
  turns: Turn[];
}

/** One row of the history list — a conversation without its turns. */
export interface HistoryEntry {
  id: string;
  title: string;
  updatedAt: number;
  /** How many turns it holds (the row's "3 turns · 2h ago"). */
  turns: number;
}

/** The editable fields of a note. */
export interface EditorDraft {
  /** 0 = a new note under `project_id`. */
  id: number;
  project_id: number;
  title: string;
  tags: string;
  kind: string;
  content: string;
}

/**
 * webview → host.
 *
 * A card is addressed by its TYPE and its id, never by the id alone: notes
 * and todos are separate id sequences (ADR-0032), so one turn can hold a
 * note 12 and a todo 12 at the same time, and looking a card up by id alone
 * would open the wrong one.
 */
export type ExtMessage =
  | { type: "sharedSelect"; threadId: string | null }
  | { type: "sharedCreate"; title: string }
  | { type: "sharedRefresh" }
  // ---- the AI provider sheet ------------------------------------------------
  // The panel used to have no entry for the AI endpoint at all: a 404 from
  // `repotory_ask` was a dead end, and the only fix lived in the desktop app's
  // settings page. These four messages let the same panel read, test and write
  // the provider it is actually using (the desktop app reads the same rows).
  | { type: "providerLoad" }
  | { type: "startServer" }
  | { type: "providerSave"; baseUrl: string; model: string; apiKey: string }
  | { type: "providerTest"; baseUrl: string; model: string; apiKey: string }
  | { type: "providerModels"; baseUrl: string; apiKey: string }
  /** Test what is actually SAVED (the stored key never leaves the host). */
  | { type: "providerTestSaved" }
  /**
   * The webview's script is up.
   *
   * The host must not push `init` on its own: `postMessage` to a webview
   * whose script has not run yet is silently dropped, so the panel would
   * come up empty. The webview says hello, the host answers with the state.
   */
  | { type: "ready" }
  /** Re-check the MCP channel and report it back on the panel's status dot. */
  | { type: "channelCheck" }
  | { type: "submit"; query: string; mode: Mode }
  | { type: "mode"; mode: Mode }
  // ---- the local conversation history ---------------------------------------
  // The panel's own conversations, kept between editor sessions. Search runs
  // HOST-side: a needle that only matched titles would silently miss the
  // conversation whose ANSWER holds the word.
  | { type: "historyLoad"; needle: string }
  | { type: "historyOpen"; id: string }
  | { type: "historyDelete"; id: string }
  | { type: "historyClear" }
  | { type: "historyNew" }
  | { type: "scopeToggle" }
  | { type: "toggleTurn"; turnId: string }
  | { type: "toggleEarlier" }
  | { type: "toggleSources"; turnId: string }
  | { type: "expandCard"; turnId: string; cardType: string; cardId: number }
  | { type: "edit"; turnId: string; cardType: string; cardId: number }
  | { type: "create"; turnId: string; cardType: string; cardId: number }
  | { type: "organize"; turnId: string; cardType: string; cardId: number }
  | { type: "save"; turnId: string; cardType: string; cardId: number; draft: EditorDraft }
  | { type: "cancelEdit"; turnId: string; cardType: string; cardId: number }
  // ---- project recognition (ADR-0044 decision 6) ----------------------------
  | { type: "pickProject"; projectId: number }
  // ---- in-flight ask control ----------------------------------------------------
  // The ask answer streams as it forms, and the reader can stop a call that is
  // taking too long, retry a failed one, or ask the same question again without
  // retyping it. These four are the panel's side of that.
  | { type: "cancelTurn"; turnId: string }
  | { type: "retryTurn"; turnId: string }
  | { type: "reaskTurn"; turnId: string }
  /**
   * Route a re-ask of an unanswered question to the tool family that fits it.
   * The two route kinds name the source-reading tools or the statistics tools;
   * the panel's "Add context" option is a local composer edit, not a message.
   */
  | { type: "clarifyTurn"; turnId: string; kind: "code" | "stats" }
  /** Copy text to the editor's clipboard (a webview has no clipboard API). */
  | { type: "copy"; text: string };
/** host → webview. */
export type ViewMessage =
  | { type: "sharedSent"; threadId: string; query: string }
  | ({ type: "sharedState" } & import("./sharedChat.js").SharedChatState)
  | { type: "init"; mode: Mode; scope: ScopeState; turns: Turn[] }
  /**
   * The state of the MCP channel the panel talks to.
   *
   * The panel cannot ask a question without it, so the header's dot says
   * whether the binary is on this machine — and, when it is not, names the
   * problem the reader can act on. The dot is a statement about a FILE, not
   * about a channel that answered: the probe resolves the binary and spawns
   * nothing, so "online" never claims a question worked.
   */
  | { type: "channel"; state: "online" | "offline" | "checking"; problem?: string }
  /** The history list, newest first, with the conversation on screen marked. */
  | { type: "history"; conversations: HistoryEntry[]; currentId: string }
  /** The feed now shows another conversation (new, opened, or cleared). */
  | { type: "conversation"; turns: Turn[]; conversationId: string }
  | { type: "turn"; turn: Turn }
  /**
   * One piece of a streaming answer.
   *
   * The ask tool emits the reply as `notifications/repotory/ask-delta`
   * notifications while the call runs; each is forwarded here and appended to
   * the turn's `answer` so the panel paints the reply as it forms. The final
   * `turn` message still carries the complete, source-annotated answer.
   */
  | { type: "askDelta"; turnId: string; delta: string }
  /**
   * One line of status, optionally with the one action that fixes it.
   *
   * A 404 from the AI endpoint used to be a sentence and nothing else; the
   * action turns it into "open AI provider settings", which is the only useful
   * next move.
   */
  | {
      type: "announce";
      level: "info" | "warn" | "error";
      message: string;
      action?: { label: string; target: "provider" | "startServer" };
    }
  /** The AI provider sheet's current state (secrets stay masked). */
  | {
      type: "providerState";
      baseUrl: string;
      model: string;
      /** True when a key is stored; the value itself is never sent. */
      hasKey: boolean;
      /** Set when the state could not be read (service down, MCP only, …). */
      error?: string;
    }
  /** The outcome of one provider-sheet action (save / test / model list). */
  | {
      type: "providerResult";
      kind: "save" | "test" | "models";
      ok: boolean;
      message: string;
      models?: string[];
      /** The base URL that actually answered, when it differs from the typed one. */
      resolvedBaseUrl?: string;
    }
  | { type: "scope"; scope: ScopeState }
  | { type: "mode"; mode: Mode }
  | {
      type: "editor";
      turnId: string;
      cardType: string;
      cardId: number;
      draft: EditorDraft;
      projects: ProjectOption[];
      proposal: boolean;
      warning?: string;
    }
  | { type: "editorError"; turnId: string; cardType: string; cardId: number; message: string }
  /** The editor closed with a saved note: the card shows the new body. */
  | { type: "saved"; turnId: string; cardType: string; cardId: number; detail: Detail }
  /** The editor closed with a created note: a new card joined the turn. */
  | { type: "created"; turnId: string; cardType: string; cardId: number; detail: Detail }
  /**
   * The projects the workspace could belong to.
   *
   * Sent when the workspace resolves to no project: the chip used to be
   * disabled there, which left the user with nothing to do (ADR-0044
   * decision 6).
   */
  | { type: "projectCandidates"; candidates: ProjectOption[] };
