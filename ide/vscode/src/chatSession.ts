// The conversation model behind the IDE chat console (ADR-0036).
//
// The panel is a conversation: a question goes in, a turn comes out, and the
// turns stay in the feed. This file owns that model — the data, the tool
// calls and the scope. The webview owns the fold state (which turns are
// collapsed), so a collapsed turn survives the next turn arriving.
//
// The thin-client discipline is unchanged and load-bearing here: the plugin
// decides WHICH tool to call and WHAT to show, never how to retrieve or rank.
// Every answer comes from the shared Go service layer:
//
//   ask   -> repotory_ask          (answer + sources, ADR-0033)
//   notes -> repotory_notes_search (hits; NO project filter — see below)
//   pages -> repotory_wiki_search  (approved pages, ADR-0032)
//
// The project lock (ADR-0036 decision 2) is a DEFAULT, not a restriction:
//
//   ask   -> the project id goes to the tool: the server really filters.
//   pages -> the project id goes to the tool: the server really filters.
//   notes -> the tool has NO project parameter, so the lock is a PRESENTATION
//           filter over the returned hits. The cost is real (a project can
//           come back with fewer than N hits) and the panel says so instead
//           of pretending the count is everything.
import { SharedChat } from "./sharedChat.js";
import { probeChat, probeModels } from "./aiProbe.js";
import { askHistory, conversationMatches, conversationTitle, newConversationId } from "./chatHistory.js";
import {
  excerpt,
  hitText,
  parseAskAnswer,
  parseConfig,
  parseOrganizeProposal,
  parseProjects,
  parseSearchHits,
  parseWikiPages,
  parseWikiRead,
  parseWorkspaceResolution,
  type NoteHit,
  type OrganizeProposal,
  type WikiPageSummary,
} from "./headless.js";
import type {
  Detail,
  EditorDraft,
  ExtMessage,
  HitCard,
  Mode,
  ProjectOption,
  SavedConversation,
  ScopeState,
  Turn,
  ViewMessage,
} from "./chatTypes.js";

/**
 * Everything the session needs from the outside world.
 *
 * A port, not a dependency on vscode: the session is testable without an
 * editor, and the MCP/HTTP split stays in one place (the extension host).
 */
export interface Transport {
  /** Call an MCP tool and return its text content. */
  callTool(name: string, args: Record<string, unknown>): Promise<string>;
  /**
   * Call a tool and receive its answer incrementally.
   *
   * Optional because only `repotory_ask` streams: a transport without it still
   * works, and `runAsk` falls back to the one-shot form. When present it
   * returns the request id, which [Transport.cancelRequest] addresses.
   */
  callToolTracked?(
    name: string,
    args: Record<string, unknown>,
    onDelta: (delta: string) => void,
    onStart: (id: number) => void,
  ): Promise<{ id: number; text: string }>;
  /** Cancel an in-flight request by its JSON-RPC id. Optional for the same reason. */
  cancelRequest?(id: number): void;
  /**
   * Write text to the editor's clipboard.
   *
   * The webview's CSP forbids its own clipboard API, so the panel asks the host,
   * which owns the editor's clipboard.
   */
  copy?(text: string): void | Promise<void>;
  /**
   * Call a headless-service RPC method (the bridge MCP does not carry).
   *
   * `timeoutMs` is for calls that legitimately take minutes (a model test, a
   * model list): the default 4 s is a health-probe budget, not an AI budget.
   */
  rpc(method: string, args: unknown[], timeoutMs?: number): Promise<unknown>;
  /** The headless service's base URL. */
  serverUrl(): string;
  /** The folder the session is standing in, if any. */
  workspacePath(): string | undefined;
  /**
   * Ask the human before a destructive action.
   *
   * Absent means NO consent: a client that cannot ask must not delete, so the
   * store is never emptied by a caller that quietly skipped the question.
   */
  confirm?(message: string, okLabel: string): Promise<boolean>;
}

/**
 * Where finished conversations are kept between editor sessions.
 *
 * A port like Transport: the session stays testable without a file, and
 * chatHistory.ts is the only thing that touches the disk.
 */
export interface ConversationHistory {
  all(): Promise<SavedConversation[]>;
  upsert(conversation: SavedConversation): Promise<void>;
  delete(id: string): Promise<void>;
  clear(): Promise<void>;
}

/** The prefix the ask tool uses when the configured AI endpoint failed. */
const ASK_ERROR_PREFIX = "error: ";

/** The prefix the ask tool uses when no AI endpoint is configured at all. */
const ASK_NO_ENDPOINT_PREFIX = "No AI endpoint is configured";

/** GetConfig's sentinel for a stored secret (service/config.go's secretMask). */
const SECRET_MASK = "********";

/** How long a provider probe may take: model calls are minutes, not pings. */
const AI_PROBE_TIMEOUT_MS = 120_000;

export class ChatSession {
  private turns: Turn[] = [];
  private counter = 0;
  private mode: Mode = "ask";
  private scope: ScopeState = { projectId: 0, projectName: "", repository: "", locked: false };

  /**
   * The ask requests still in flight, by turn id.
   *
   * The id is the JSON-RPC request id the transport handed back, so "stop this
   * question" addresses the exact call the reader started — never a later one
   * that happens to be running. Cleared when the call settles.
   */
  private inFlight = new Map<string, number>();

  /**
   * Turns the reader has stopped.
   *
   * A cancelled call settles as "stopped", not as an error: the model was
   * still working when the reader chose to stop it, and blaming the endpoint
   * for that would be wrong. Cleared when the turn settles.
   */
  private cancelled = new Set<string>();

  /** The conversation the feed is showing; its id is what history saves. */
  private conversationId = newConversationId();

  /** Set by the extension: the scope changed (the status bar shows it). */
  onScopeChanged?: (scope: ScopeState) => void;

  private readonly shared: SharedChat;

  constructor(
    private readonly transport: Transport,
    private readonly post: (message: ViewMessage) => void,
    /**
     * Where finished conversations are kept. Undefined in tests and in any
     * caller that only wants the in-memory feed — history is an addition,
     * never a precondition for asking.
     */
    private readonly history?: ConversationHistory,
  ) {
    this.shared = new SharedChat(transport, state => this.post({
      type: "sharedState", ...state, turns: state.threadId ? state.turns : this.turns,
    }));
  }

  setVisible(visible: boolean): void { this.shared.setVisible(visible); }

  dispose(): void { this.shared.dispose(); }

  /** The panel came on screen: hand it the state it needs to render. */
  init(): void {
    this.post({ type: "init", mode: this.mode, scope: this.scope, turns: this.turns });
    void this.refreshScope();
    // The panel needs the provider state EARLIER than the sheet: the empty
    // state has to say whether the reader can ask yet, and it must not lie.
    // The read is quiet on purpose — the "start the service" notice belongs
    // to the moment the provider sheet is opened, not to every panel open.
    void this.loadProviderQuiet();
  }

  /** The current scope, for the status bar and the command palette. */
  currentScope(): ScopeState {
    return this.scope;
  }

  /** A one-line description of the scope ("Cinder · pay-common"). */
  scopeLabel(): string {
    if (!this.scope.projectId) return "";
    return this.scope.repository
      ? `${this.scope.projectName} · ${this.scope.repository}`
      : this.scope.projectName;
  }

  // ------------------------------------------------------- the local history
  //
  // The panel's own conversations, kept in a file next to the extension's
  // state. Nothing here goes through MCP or the local service: a history list
  // is per-user and local, and opening an old conversation must work while
  // the AI endpoint is down.

  /** Start a fresh conversation; the one on screen is saved first. */
  async newConversation(): Promise<void> {
    await this.persist();
    await this.resetFeed();
    await this.postHistory();
  }

  /** Show a saved conversation. */
  async openConversation(id: string): Promise<void> {
    await this.persist();
    const saved = await this.findConversation(id);
    if (!saved) {
      this.announce("warn", "That conversation is no longer in the history.");
      await this.postHistory();
      return;
    }
    // History is local, so opening one leaves the shared surface: the feed
    // cannot show a local conversation and a shared one at the same time.
    if (this.shared.active) await this.shared.select(null);
    this.turns = saved.turns.map(restored);
    this.counter = highestTurnNumber(this.turns);
    this.conversationId = saved.id;
    this.post({ type: "conversation", turns: this.turns, conversationId: this.conversationId });
    await this.postHistory();
  }

  /** Remove one saved conversation, after asking. */
  async deleteConversation(id: string): Promise<void> {
    const store = this.history;
    if (!store) return;
    const saved = await this.findConversation(id);
    const title = saved?.title ?? "this conversation";
    const ok = await this.transport.confirm?.(
      `Delete “${title}” from this panel's history?`,
      "Delete",
    );
    if (!ok) return;
    try {
      await store.delete(id);
    } catch (err) {
      this.announce("error", `Could not delete that conversation: ${errorText(err)}`);
      return;
    }
    // The row on screen is gone: showing it while the list no longer has it
    // would be a conversation that cannot be saved again under its own name.
    if (id === this.conversationId) await this.resetFeed();
    await this.postHistory();
  }

  /** Empty the history, after asking. The feed keeps what is on screen. */
  async clearHistory(): Promise<void> {
    const store = this.history;
    if (!store) return;
    let count = 0;
    try {
      count = (await store.all()).length;
    } catch {
      return;
    }
    if (!count) return;
    const ok = await this.transport.confirm?.(
      `Delete all ${count} saved conversation${count === 1 ? "" : "s"}? This cannot be undone.`,
      "Clear all",
    );
    if (!ok) return;
    try {
      await store.clear();
    } catch (err) {
      this.announce("error", `Could not clear the history: ${errorText(err)}`);
      return;
    }
    await this.postHistory();
  }

  /** Hand the panel the list it shows in the history sheet. */
  async postHistory(needle = ""): Promise<void> {
    const store = this.history;
    if (!store) {
      this.post({ type: "history", conversations: [], currentId: this.conversationId });
      return;
    }
    try {
      const all = await store.all();
      this.post({
        type: "history",
        currentId: this.conversationId,
        conversations: all
          .filter((c) => conversationMatches(c, needle))
          .map((c) => ({ id: c.id, title: c.title, updatedAt: c.updatedAt, turns: c.turns.length })),
      });
    } catch (err) {
      // A history that cannot be read is not a panel that cannot answer.
      this.announce("warn", `Could not read the conversation history: ${errorText(err)}`);
      this.post({ type: "history", conversations: [], currentId: this.conversationId });
    }
  }

  private async findConversation(id: string): Promise<SavedConversation | undefined> {
    const store = this.history;
    if (!store) return undefined;
    try {
      return (await store.all()).find((c) => c.id === id);
    } catch {
      return undefined;
    }
  }

  /** Empty the feed and start a new conversation id (the old one is saved). */
  private async resetFeed(): Promise<void> {
    if (this.shared.active) await this.shared.select(null);
    this.turns = [];
    this.counter = 0;
    this.conversationId = newConversationId();
    this.post({ type: "conversation", turns: [], conversationId: this.conversationId });
  }

  /**
   * Write the conversation to the history store.
   *
   * Card bodies are dropped — they are fetched again when a card is opened,
   * and a note body frozen at save time would go stale without saying so. A
   * turn still in flight is not stored: it has no answer to come back to.
   *
   * A failed write is swallowed: history is an addition, never a precondition
   * for asking, and the announce bar has nothing better to say about it.
   */
  private async persist(): Promise<void> {
    const store = this.history;
    if (!store) return;
    const finished = this.turns.filter((t) => t.state !== "pending");
    if (!finished.length) return;
    try {
      await store.upsert({
        id: this.conversationId,
        title: conversationTitle(finished[0]?.query ?? ""),
        updatedAt: Date.now(),
        turns: finished.map((t) => ({
          ...t,
          cards: t.cards?.map((c) => ({ ...c, detail: undefined })),
        })),
      });
    } catch {
      /* see above */
    }
  }

  /**
   * Resolve the workspace into a project and lock the panel to it.
   *
   * The matching rules live server-side on purpose: the MCP tools resolve the
   * same path, and a TypeScript reimplementation would let the panel and an
   * agent's repotory_context disagree about which knowledge a session gets.
   *
   * The resolution itself is the read-only `repotory_workspace_resolve` tool
   * (ADR-0062) — the MCP twin of the ResolveWorkspacePath binding, which calls
   * the same server-side matcher. The project lock therefore needs the MCP
   * channel, not a running local service: with no MCP channel there is no
   * project id to lock to, and the panel says so and searches across projects
   * rather than pretending it is scoped.
   */
  async refreshScope(): Promise<void> {
    const dir = this.transport.workspacePath();
    if (!dir) {
      this.setScope({ projectId: 0, projectName: "", repository: "", locked: false });
      return;
    }
    try {
      const raw = await this.transport.callTool("repotory_workspace_resolve", { path: dir });
      const res = parseWorkspaceResolution(raw);
      if (res.Project) {
        const repository = res.Repository?.path
          ? res.Repository.path.split(/[\\/]/).pop() ?? ""
          : "";
        this.setScope({
          projectId: Number(res.Project.id ?? 0),
          projectName: res.Project.name ?? "",
          repository,
          locked: true,
        });
        return;
      }
      this.setScope({ projectId: 0, projectName: "", repository: "", locked: false });
      this.announce(
        "warn",
        "This folder is not in the knowledge base yet — pick a project, or search across all of them.",
      );
      // The candidates ARE the next step (ADR-0044 decision 6): the chip used
      // to be disabled here, which left the reader with nothing to do.
      this.post({
        type: "projectCandidates",
        candidates: (res.Candidates ?? []).map((p) => ({ id: Number(p.id ?? 0), name: p.name ?? "" })),
      });
    } catch {
      this.setScope({ projectId: 0, projectName: "", repository: "", locked: false });
      this.announce(
        "warn",
        "The Cinder MCP channel is not reachable — the project lock needs it, so the panel searches across all projects.",
      );
    }
  }

  /** The messages the webview sends. */
  async handle(msg: ExtMessage): Promise<void> {
    switch (msg.type) {
      case "sharedSelect":
        await this.shared.select(msg.threadId);
        break;
      case "sharedCreate":
        await this.shared.create(msg.title);
        break;
      case "sharedRefresh":
        await this.shared.refresh();
        break;
      case "submit":
        await this.run(msg.query, msg.mode);
        break;
      // ---- the local conversation history ------------------------------------
      case "historyLoad":
        await this.postHistory(msg.needle);
        break;
      case "historyOpen":
        await this.openConversation(msg.id);
        break;
      case "historyDelete":
        await this.deleteConversation(msg.id);
        break;
      case "historyClear":
        await this.clearHistory();
        break;
      case "historyNew":
        await this.newConversation();
        break;
      case "mode":
        this.mode = msg.mode;
        if (msg.mode !== "ask" && this.shared.active) await this.shared.select(null);
        break;
      case "scopeToggle":
        await this.toggleScope();
        break;
      case "expandCard":
        await this.expandCard(msg.turnId, msg.cardType, msg.cardId);
        break;
      case "edit":
        await this.openEditorForNote(msg.turnId, msg.cardType, msg.cardId);
        break;
      case "create":
        await this.openEditorForNew(msg.turnId, msg.cardType, msg.cardId);
        break;
      case "organize":
        await this.organizeNote(msg.turnId, msg.cardType, msg.cardId);
        break;
      case "save":
        await this.saveDraft(msg.turnId, msg.cardType, msg.cardId, msg.draft);
        break;
      case "cancelEdit":
        // The webview already restored the card on its own; nothing to undo.
        break;
      case "pickProject":
        await this.bindWorkspaceToProject(msg.projectId);
        break;
      // ---- in-flight ask control -------------------------------------------
      case "cancelTurn":
        await this.cancelTurn(msg.turnId);
        break;
      case "retryTurn":
      case "reaskTurn":
        await this.reaskTurn(msg.turnId);
        break;
      // The routed re-ask behind an unanswered turn's two route options. The
      // reader's "Add context" option is a local composer edit, so it sends
      // no message (handled webview-side, like the card's "Ask about this").
      case "clarifyTurn":
        await this.reaskRouted(msg.turnId, msg.kind);
        break;
      case "copy":
        // The webview has no clipboard API under its CSP; the host writes it.
        await this.transport.copy?.(msg.text);
        break;
      // ---- the AI provider sheet -------------------------------------------
      // The panel used to have no way to name its own model endpoint: a 404 was
      // the last thing it could say. These four land on the SAME settings rows
      // the desktop app writes, so the two clients never disagree about which
      // endpoint answers.
      case "providerLoad":
        await this.loadProvider();
        break;
      case "providerSave":
        await this.saveProvider(msg.baseUrl, msg.model, msg.apiKey);
        break;
      case "providerTest":
        await this.testProvider(msg.baseUrl, msg.model, msg.apiKey);
        break;
      case "providerModels":
        await this.fetchProviderModels(msg.baseUrl, msg.apiKey);
        break;
      case "providerTestSaved":
        await this.testSavedProvider();
        break;
      default:
        break;
    }
  }

  // ------------------------------------------------------ project recognition

  /**
   * File the workspace folder under a project (ADR-0044 decision 6).
   *
   * The binding is a write, so it lives on the HTTP bridge and has no MCP
   * twin — which project a workspace belongs to is a human decision.
   */
  private async bindWorkspaceToProject(projectId: number): Promise<void> {
    const dir = this.transport.workspacePath();
    if (!dir) {
      this.announce("error", "Open a folder first — there is no workspace to file.");
      return;
    }
    try {
      await this.transport.rpc("BindWorkspaceToProject", [dir, projectId]);
      await this.refreshScope();
      this.announce("info", "This folder now belongs to that project.");
    } catch (err) {
      this.announce(
        "error",
        `Could not file this folder: ${err instanceof Error ? err.message : String(err)}`,
      );
    }
  }

  // ------------------------------------------------------- the AI provider
  //
  // The panel used to have no entry for the model endpoint it depends on: a
  // 404 from `repotory_ask` was the last thing it could say, and the only fix
  // lived in the desktop app's settings page. These handlers read and write the
  // SAME settings rows the desktop UI uses — over MCP since ADR-0063: the
  // config read/write pair is catalogue-covered, so the panel needs no local
  // service to configure an endpoint (an IDE-only user previously had no
  // entry point at all).

  /** The saved chat provider, as far as a client is allowed to see it. */
  private async readSavedProvider(): Promise<{ baseUrl: string; model: string; hasKey: boolean }> {
    const raw = await this.transport.callTool("repotory_config_get", {});
    const config = parseConfig(raw);
    return {
      baseUrl: config["ai_chat_base_url"] ?? "",
      model: config["ai_chat_model"] ?? "",
      // GetConfig masks a stored secret with this sentinel (service/config.go);
      // the sentinel means "a key is set", never the key itself.
      hasKey: (config["ai_chat_api_key"] ?? "") === SECRET_MASK,
    };
  }

  private async loadProvider(): Promise<void> {
    try {
      const saved = await this.readSavedProvider();
      this.post({ type: "providerState", ...saved });
    } catch (err) {
      this.post({
        type: "providerState",
        baseUrl: "",
        model: "",
        hasKey: false,
        error: serviceOfflineHint(err),
      });
      // The provider settings live in the service (ADR-0044 decision 5): with
      // no service there is nothing to read and nothing to save. Offer the
      // one-click start right where the gap is felt (ADR-0063 A-light).
      this.announce("warn", "AI provider settings need the local Cinder service — start it with one click.", {
        label: "启动本地服务",
        target: "startServer",
      });
    }
  }

  /**
   * Report the saved provider when the panel opens, without the setup notice.
   *
   * `loadProvider()` announces when the read fails; that notice belongs to the
   * moment the user OPENS the provider sheet. The panel needs the state before
   * that — the empty state tells the reader whether they can ask yet — so it
   * reads quietly and stays silent on failure, keeping its own default until
   * the sheet is opened for the actionable message.
   */
  private async loadProviderQuiet(): Promise<void> {
    try {
      const saved = await this.readSavedProvider();
      this.post({ type: "providerState", ...saved });
    } catch {
      /* the panel's default stands; loadProvider() owns the notice */
    }
  }

  private async saveProvider(baseUrl: string, model: string, apiKey: string): Promise<void> {
    try {
      const base = baseUrl.trim();
      const name = model.trim();
      if (!base || !name) throw new Error("Base URL and model are both required.");
      // The MCP client returns a tool's text verbatim, including the "error: …"
      // text of a failed call (IsError results do not throw here) — the same
      // discriminator the ask path uses.
      const write = async (key: string, value: string): Promise<void> => {
        const text = await this.transport.callTool("repotory_config_update", { key, value });
        if (text.trimStart().startsWith("error: ")) {
          throw new Error(text.trimStart().slice("error: ".length));
        }
      };
      await write("ai_chat_base_url", base);
      await write("ai_chat_model", name);
      // A blank key means "keep what is stored": writing the mask back would
      // replace the real credential with asterisks.
      if (apiKey.trim() && apiKey.trim() !== SECRET_MASK) {
        await write("ai_chat_api_key", apiKey.trim());
      }
      const saved = await this.readSavedProvider();
      this.post({ type: "providerState", ...saved });
      this.post({
        type: "providerResult",
        kind: "save",
        ok: true,
        message: "✓ Saved. Chat questions in this panel now use this endpoint.",
      });
    } catch (err) {
      this.post({
        type: "providerResult",
        kind: "save",
        ok: false,
        message: `Save failed: ${serviceOfflineHint(err)}`,
      });
    }
  }

  private async testProvider(baseUrl: string, model: string, apiKey: string): Promise<void> {
    try {
      const base = baseUrl.trim();
      const name = model.trim();
      const key = apiKey.trim();
      if (!base || !name) throw new Error("Base URL and model are both required.");
      // No key typed: when the form matches the SAVED provider, "test" can
      // also mean "test what is stored" — but that goes through the local
      // service, because the stored key never leaves the host. Every other
      // case probes the endpoint DIRECTLY, so it works while the desktop app
      // — and with it the service — is not running.
      const saved = !key ? await this.readSavedProvider().catch(() => null) : null;
      const testSaved = saved !== null && saved.hasKey && saved.baseUrl === base && saved.model === name;
      const result: { reply?: string; resolved_base_url?: string } = testSaved
        ? ((await this.transport.rpc("TestAIChatConfigured", [], AI_PROBE_TIMEOUT_MS)) as {
            reply?: string;
            resolved_base_url?: string;
          })
        : await probeChat(base, name, key).then((p) => ({ reply: p.reply, resolved_base_url: p.resolvedBaseUrl }));
      const reply = (result?.reply ?? "").trim();
      this.post({
        type: "providerResult",
        kind: "test",
        ok: true,
        message: reply ? `✓ Endpoint answered: ${reply.slice(0, 80)}` : "✓ Endpoint answered.",
        resolvedBaseUrl: result?.resolved_base_url,
      });
    } catch (err) {
      const text = errorText(err);
      // An auth failure on a keyless probe usually means the endpoint needs
      // the key the user has not typed (or the saved one, which only the
      // local service can test) — name both ways out.
      const hint =
        !apiKey.trim() && /auth failed/i.test(text)
          ? `${text}. This endpoint requires a key — type it above, or start the local service (Cinder: Start Local Service) so the saved one can be read.`
          : aiFailureHint(text);
      this.post({
        type: "providerResult",
        kind: "test",
        ok: false,
        message: `Test failed: ${hint}`,
      });
    }
  }

  private async testSavedProvider(): Promise<void> {
    try {
      const result = (await this.transport.rpc("TestAIChatConfigured", [], AI_PROBE_TIMEOUT_MS)) as {
        reply?: string;
        resolved_base_url?: string;
      };
      const reply = (result?.reply ?? "").trim();
      this.post({
        type: "providerResult",
        kind: "test",
        ok: true,
        message: reply ? `✓ Saved endpoint answered: ${reply.slice(0, 80)}` : "✓ Saved endpoint answered.",
        resolvedBaseUrl: result?.resolved_base_url,
      });
    } catch (err) {
      this.post({
        type: "providerResult",
        kind: "test",
        ok: false,
        message: `Test failed: ${serviceOfflineHint(err)}`,
      });
    }
  }

  private async fetchProviderModels(baseUrl: string, apiKey: string): Promise<void> {
    try {
      const base = baseUrl.trim();
      if (!base) throw new Error("A base URL is required to fetch models.");
      // DIRECT probe: the model list is the endpoint's own, so the extension
      // asks the endpoint — the local service does not need to be running
      // while the user is setting this up.
      const probe = await probeModels(base, apiKey);
      const models = probe.models;
      this.post({
        type: "providerResult",
        kind: "models",
        ok: true,
        models,
        message: `${models.length} model${models.length === 1 ? "" : "s"} reported by the endpoint.`,
        resolvedBaseUrl: probe.resolvedBaseUrl,
      });
    } catch (err) {
      this.post({
        type: "providerResult",
        kind: "models",
        ok: false,
        message: `Fetch failed: ${aiFailureHint(err)}`,
      });
    }
  }

  /**
   * Ask one question and append the turn to the feed.
   *
   * Public because the command palette asks the same way: a command appends a
   * turn to the conversation instead of replacing its result (ADR-0036).
   */
  async run(query: string, mode?: Mode): Promise<void> {
    const text = query.trim();
    if (!text) return;
    if (this.shared.active && (mode ?? this.mode) === "ask") {
      const threadId = this.shared.threadId!;
      const sent = await this.shared.send(text, async (question, history) => {
        const args: Record<string, unknown> = { query: question };
        if (history.length) args.history = history;
        const result = await this.transport.callTool("repotory_ask", args);
        if (result.startsWith(ASK_ERROR_PREFIX)) {
          throw new Error(aiFailureHint(result.slice(ASK_ERROR_PREFIX.length).trim()));
        }
        if (result.startsWith(ASK_NO_ENDPOINT_PREFIX)) throw new Error("Configure the Cinder AI provider to answer shared questions.");
        return result;
      });
      if (sent) this.post({ type: "sharedSent", threadId, query: text });
      return;
    }
    if (this.shared.active) await this.shared.select(null);
    const turn: Turn = {
      id: `turn-${++this.counter}`,
      mode: mode ?? this.mode,
      query: text,
      state: "pending",
    };
    this.turns.push(turn);
    this.post({ type: "turn", turn });
    try {
      if (turn.mode === "ask") await this.runAsk(turn);
      else if (turn.mode === "notes") await this.runNotes(turn);
      else await this.runPages(turn);
    } catch (err) {
      if (this.cancelled.delete(turn.id)) {
        // The reader stopped it: settle as stopped, keeping whatever streamed
        // in. Not an error — the model was still working when the reader chose
        // to stop it, and blaming the endpoint would be the wrong lesson.
        turn.state = "done";
        turn.cancelled = true;
        if (!turn.answer) turn.answer = "Stopped before an answer arrived.";
        this.post({ type: "turn", turn });
      } else {
        turn.state = "error";
        turn.error = aiFailureHint(err instanceof Error ? err.message : String(err));
        this.post({ type: "turn", turn });
        // The failure now sits where the reader is looking — in the turn, under
        // the question. The bar only carries what the feed cannot: the button
        // that opens the fix, and a one-line pointer to it (never the same error
        // text twice).
        if (turn.mode === "ask" && needsProvider(turn.error)) {
          this.announce("error", "The AI provider needs a fix — open it to repair this.", {
            label: "Configure AI provider",
            target: "provider",
          });
        }
      }
    }
    // A stop that arrived after the answer did is still a stop the reader
    // asked for, but the turn settled normally — drop the flag so it cannot
    // outlive the request it described.
    this.cancelled.delete(turn.id);
    // After the turn settles — a failed turn is history too, and a failed
    // answer is exactly the one worth finding again.
    await this.persist();
    await this.postHistory();
  }

  // ------------------------------------------------ in-flight ask control

  /**
   * Stop a turn that is still being answered.
   *
   * The transport cancels the JSON-RPC request; the turn settles as
   * "cancelled" with whatever had streamed in. Stopping is a reader decision,
   * not a failure, so the panel never blames the endpoint for it.
   */
  async cancelTurn(turnId: string): Promise<void> {
    const id = this.inFlight.get(turnId);
    if (id == null) return;
    this.cancelled.add(turnId);
    this.transport.cancelRequest?.(id);
    // The request's promise settles with an error when the server honours the
    // cancellation; run()'s catch sees the cancelled flag and settles the turn
    // as stopped instead of failed.
  }

  /**
   * Ask the same question again, as a new turn.
   *
   * Used by both "Retry" (a failed turn) and "Re-ask" (a turn that answered):
   * the feed is a history, so the previous attempt stays and the new question
   * joins it as its own turn — the reader keeps the thread and the new answer
   * is read in the same sequence.
   */
  async reaskTurn(turnId: string): Promise<void> {
    const previous = this.turns.find((t) => t.id === turnId);
    if (!previous) return;
    await this.run(previous.query, previous.mode);
  }

  /**
   * Re-ask [turnId]'s question routed to the tool family [kind] fits.
   *
   * Mirrors the JetBrains panel's reaskRouted: the routing instruction is
   * appended in-band in parentheses, so the model sees a concrete handle ("use
   * grep_code / read_source_file" or "read the Live measurements / call
   * query_daily_stats") instead of defaulting to knowledge-base search. This is
   * the next round: the previous unanswered attempt stays in the feed and the
   * routed re-ask joins it as its own turn. The webview's "Add context" option
   * does NOT reach here - it is a local composer edit, so it has no host
   * method and sends no message.
   */
  async reaskRouted(turnId: string, kind: "code" | "stats"): Promise<void> {
    const previous = this.turns.find((t) => t.id === turnId);
    if (!previous) return;
    const instruction =
      kind === "code"
        ? "Answer by inspecting the ACTUAL source code, not the knowledge base: use list_repo_files to find the file, grep_code to locate the symbol, read_source_file to read the body. Anchor repo_path to this project's repositories. If the source gives no reason, say so rather than guess."
        : "Answer from the code-change statistics, not the knowledge base: read the Live measurements block when it is present, otherwise call query_daily_stats (resolve the project with list_projects first). Report the real numbers.";
    await this.run(`${previous.query}\n\n(${instruction})`, previous.mode);
  }

  // --------------------------------------------------------------- the turns

  /**
   * Ask mode: `repotory_ask` answers with a reply and a source list (ADR-0033).
   *
   * Two failure shapes have to be told apart. The tool reports a configured
   * endpoint that failed as a TEXT error, not as a protocol error — it comes
   * back as a normal result whose body starts with "error: ". Treating that as
   * an answer would put a failure in the feed in the shape of knowledge.
   */
  private async runAsk(turn: Turn): Promise<void> {
    const args: Record<string, unknown> = { query: turn.query };
    if (this.scope.locked && this.scope.projectId) args.project_id = this.scope.projectId;
    // The earlier exchanges of THIS conversation, so a follow-up ("and that
    // one?") has something to point at. Retrieval only finds what the words
    // match, and the words of a follow-up match nothing.
    const history = askHistory(this.turns);
    if (history.length) args.history = history;

    // Stream the answer as it forms. The ask tool emits the reply as deltas
    // while the model is still answering; painting them as they arrive replaces
    // a spinner that sits there for the whole (often multi-second) call. The
    // transport may not support it (a test double, an older client) — the
    // one-shot form below is the same call and the panel cannot tell.
    if (this.transport.callToolTracked) {
      try {
        const { text } = await this.transport.callToolTracked(
          "repotory_ask",
          args,
          (delta) => {
            // The accumulated text lives ON the turn, so a cancellation that
            // arrives mid-stream still has the partial answer to settle with.
            turn.answer = (turn.answer ?? "") + delta;
            this.post({ type: "askDelta", turnId: turn.id, delta });
          },
          (id) => this.inFlight.set(turn.id, id),
        );
        this.settleAsk(turn, text);
      } finally {
        this.inFlight.delete(turn.id);
      }
      return;
    }
    this.settleAsk(turn, await this.transport.callTool("repotory_ask", args));
  }

  /**
   * Turn a completed `repotory_ask` response into the turn's final state.
   *
   * The order matters: the verbatim fallback is decided FIRST, and the
   * empty-answer note only applies to a reply that really came back empty.
   */
  private settleAsk(turn: Turn, text: string): void {
    if (text.startsWith(ASK_ERROR_PREFIX)) {
      throw new Error(text.slice(ASK_ERROR_PREFIX.length).trim() || "The AI endpoint failed.");
    }
    if (text.startsWith(ASK_NO_ENDPOINT_PREFIX)) {
      this.announce(
        "warn",
        "No AI endpoint is configured — Cinder answered with keyword matches, not an answer.",
      );
    }

    const parsed = parseAskAnswer(text);
    turn.state = "done";
    // A source list that does not parse is shown VERBATIM: the raw text still
    // carries the sources, and a half-parsed list would hide which ones.
    turn.answer = parsed.parsed ? parsed.answer : parsed.raw;
    turn.verbatim = !parsed.parsed;
    turn.sources = parsed.parsed ? parsed.sources : [];
    if (parsed.parsed && !parsed.answer.trim()) {
      // An empty answer is a fact, not a blank panel: say so rather than
      // showing nothing under the question.
      turn.answer = "The service returned an empty answer.";
    }
    this.post({ type: "turn", turn });
  }

  /**
   * Notes mode: `repotory_notes_search`.
   *
   * The tool has NO project parameter — `path` only re-ranks. So the project
   * lock is applied HERE, over the returned hits. The panel says how many of
   * them belong to the locked project, because "3 hits" would otherwise read
   * as "3 hits in this project" and be wrong.
   */
  private async runNotes(turn: Turn): Promise<void> {
    const args: Record<string, unknown> = { query: turn.query };
    const dir = this.transport.workspacePath();
    if (dir) args.path = dir;
    const text = await this.transport.callTool("repotory_notes_search", args);
    const cards = parseSearchHits(text).map(toCard);
    if (this.scope.locked && this.scope.projectId) {
      const kept = cards.filter((card) => card.project_id === this.scope.projectId);
      turn.cards = kept;
      if (kept.length !== cards.length) {
        turn.scopeNote =
          `Locked to ${this.scope.projectName}: ${kept.length} of ${cards.length} matches shown. ` +
          `The notes tool has no project filter, so the panel filtered the list.`;
      }
    } else {
      turn.cards = cards;
    }
    turn.state = "done";
    this.post({ type: "turn", turn });
  }

  /**
   * Pages mode: `repotory_wiki_search`.
   *
   * Here the project scope IS a server-side filter: a project scope means
   * "that project's pages PLUS the global ones" (ADR-0031), which is why the
   * scope note mentions the global pages.
   */
  private async runPages(turn: Turn): Promise<void> {
    const args: Record<string, unknown> = { query: turn.query };
    const locked = this.scope.locked && this.scope.projectId > 0;
    if (locked) args.project_id = this.scope.projectId;
    const text = await this.transport.callTool("repotory_wiki_search", args);
    turn.cards = parseWikiPages(text).map(toWikiCard);
    if (locked) {
      turn.scopeNote = `Scoped to ${this.scope.projectName} — that project's pages and the global ones.`;
    }
    turn.state = "done";
    this.post({ type: "turn", turn });
  }

  // ------------------------------------------------------------- the scope

  private setScope(scope: ScopeState): void {
    this.scope = scope;
    this.post({ type: "scope", scope });
    this.onScopeChanged?.(scope);
  }

  /**
   * Unlock (or re-lock) the project.
   *
   * The lock is a default, not a restriction: opening the chip puts the panel
   * back to cross-project, and the chip says which of the two it is.
   */
  private async toggleScope(): Promise<void> {
    if (!this.scope.projectId) {
      this.announce(
        "warn",
        "This workspace does not resolve to a Cinder project yet — pick one from the project chip to lock the panel to it.",
      );
      return;
    }
    const locked = !this.scope.locked;
    this.setScope({ ...this.scope, locked });
    this.announce(
      "info",
      locked
        ? `Locked to ${this.scope.projectName}.`
        : `Searching across all projects — ${this.scope.projectName} is not filtered in.`,
    );
  }

  // ------------------------------------------------------------- the cards

  /**
   * One card of a turn, by type AND id.
   *
   * Notes and todos are separate id sequences (ADR-0032), so one turn can
   * hold a note 12 and a todo 12 at the same time — looking a card up by id
   * alone would open the wrong one.
   */
  private findCard(turn: Turn | undefined, cardType: string, cardId: number): HitCard | undefined {
    return (turn?.cards ?? []).find((c) => c.type === cardType && c.id === cardId);
  }

  /** Read the full body of a card, in place, inside its turn. */
  private async expandCard(turnId: string, cardType: string, cardId: number): Promise<void> {
    const turn = this.turns.find((t) => t.id === turnId);
    if (!turn) return;
    const card = this.findCard(turn, cardType, cardId);
    if (!card || card.detail) return;
    try {
      card.detail = await this.readDetail(card);
    } catch (err) {
      // The card must not sit on "Loading…" forever: it carries the failure
      // instead, so the reader sees WHY the body is missing — in the card the
      // reader just opened, not again in the bar above.
      const message = err instanceof Error ? err.message : String(err);
      card.detail = {
        type: card.type,
        id: card.id,
        project_id: card.project_id,
        title: card.title,
        body: message,
        source: "error",
      };
    }
    this.post({ type: "turn", turn });
  }

  /**
   * The full body of one hit.
   *
   * Notes have a row to read (repotory_notes_read → the whole note); todos
   * do not — the matched excerpt is the most the search contract returns, so
   * the card says "excerpt" rather than pretending it is the full item. An
   * approved knowledge page is read with the page tool (ADR-0032): the two id
   * spaces are separate, so the wrong tool would answer about the wrong thing.
   */
  private async readDetail(card: HitCard): Promise<Detail> {
    if (card.type === "wiki") {
      try {
        const page = parseWikiRead(await this.transport.callTool("repotory_wiki_read", { id: card.id }));
        if (page) {
          return {
            type: "wiki",
            id: page.id,
            project_id: page.project_id,
            title: page.title,
            body: page.content,
            source: "wiki",
            updated_at: page.updated_at,
            pageKind: page.kind,
            slug: page.slug,
          };
        }
      } catch {
        /* fall through to the excerpt below */
      }
      return {
        type: "wiki",
        id: card.id,
        project_id: card.project_id,
        title: card.title,
        body: card.snippet,
        source: "snippet",
        pageKind: card.pageKind,
        slug: card.slug,
      };
    }
    if (card.type === "todo") {
      // A todo has NO row to read: the matched excerpt is all the search
      // contract returns. Asking for it by id would answer about the NOTE
      // with that id — notes and todos are separate id sequences (ADR-0032),
      // so the ids can collide and the reader would get the wrong item.
      return {
        type: "todo",
        id: card.id,
        project_id: card.project_id,
        title: card.title,
        body: card.snippet,
        source: "snippet",
      };
    }
    try {
      const detail = parseNoteRead(await this.transport.callTool("repotory_notes_read", { id: card.id }));
      if (detail) return detail;
    } catch {
      /* fall through to the snippet below */
    }
    return {
      type: card.type,
      id: card.id,
      project_id: card.project_id,
      title: card.title,
      body: card.snippet,
      source: "snippet",
    };
  }

  // ------------------------------------------------------- note maintenance

  /** The project list for the editor's project dropdown. */
  private async fetchProjectOptions(): Promise<ProjectOption[]> {
    try {
      return parseProjects(await this.transport.callTool("repotory_projects_list", {}));
    } catch {
      // A missing dropdown degrades to the read-only project chip; the rest of
      // the editor works without it.
      return [];
    }
  }

  /** Open the editor on an existing note (its stored fields). */
  private async openEditorForNote(turnId: string, cardType: string, cardId: number): Promise<void> {
    try {
      const detail = parseNoteRead(await this.transport.callTool("repotory_notes_read", { id: cardId }));
      if (!detail) {
        this.announce("error", `Note ${cardId} could not be read — nothing to edit.`);
        return;
      }
      const projects = await this.fetchProjectOptions();
      this.post({
        type: "editor",
        turnId,
        cardType,
        cardId,
        draft: {
          id: detail.id,
          project_id: detail.project_id,
          title: detail.title,
          tags: detail.tags ?? "",
          kind: detail.kind ?? "knowledge",
          content: detail.body,
        },
        projects,
        proposal: false,
      });
    } catch (err) {
      this.announce("error", err instanceof Error ? err.message : String(err));
    }
  }

  /** Open the editor on a new note under the card's project. */
  private async openEditorForNew(turnId: string, cardType: string, cardId: number): Promise<void> {
    const turn = this.turns.find((t) => t.id === turnId);
    const card = this.findCard(turn, cardType, cardId);
    const projectId = card?.project_id ?? this.scope.projectId;
    if (!projectId) {
      this.announce("error", "There is no project to put the new note in.");
      return;
    }
    const projects = await this.fetchProjectOptions();
    this.post({
      type: "editor",
      turnId,
      cardType,
      cardId,
      draft: { id: 0, project_id: projectId, title: "", tags: "", kind: "knowledge", content: "" },
      projects,
      proposal: false,
    });
  }

  /**
   * Run the AI tidy and open its PROPOSAL in the editor.
   *
   * The service writes nothing: the proposal lands in the same editor a manual
   * edit uses, so reviewing machine-generated wording IS the edit flow, and
   * only the user's save persists it (ADR-0015: the human gate is the save).
   */
  private async organizeNote(turnId: string, cardType: string, cardId: number): Promise<void> {
    try {
      const text = await this.transport.callTool("repotory_notes_organize", { id: cardId });
      const proposal: OrganizeProposal | undefined = parseOrganizeProposal(text);
      if (!proposal) {
        this.announce("error", "AI tidy failed: the service returned no usable proposal.");
        return;
      }
      const stored = parseNoteRead(await this.transport.callTool("repotory_notes_read", { id: cardId }));
      const projects = await this.fetchProjectOptions();
      this.post({
        type: "editor",
        turnId,
        cardType,
        cardId,
        draft: {
          id: proposal.note_id || cardId,
          project_id: stored?.project_id ?? 0,
          title: proposal.title,
          tags: proposal.tags,
          kind: stored?.kind ?? "knowledge",
          content: proposal.content,
        },
        projects,
        proposal: true,
        warning: proposal.warning,
      });
    } catch (err) {
      this.announce("error", err instanceof Error ? err.message : String(err));
    }
  }

  /**
   * Persist an editor draft: update in place, or create under the project.
   *
   * Fields are written first, the project move second: a failed move (the HTTP
   * service is down — MCP works without it) must not lose the edit the user
   * just made. After a successful save the freshly written note replaces the
   * editor, so what is on screen is what is in the store.
   */
  private async saveDraft(
    turnId: string,
    cardType: string,
    cardId: number,
    draft: EditorDraft,
  ): Promise<void> {
    const turn = this.turns.find((t) => t.id === turnId);
    try {
      if (draft.id) {
        const updatedText = await this.transport.callTool("repotory_notes_update", {
          id: draft.id,
          content: draft.content,
          title: draft.title,
          tags: draft.tags,
          category: draft.kind,
        });
        let detail = parseNoteRead(updatedText);
        if (!detail) {
          // The update succeeded (no throw) but the payload is unusable: one
          // more read gets the truth rather than trusting a guess.
          detail = parseNoteRead(await this.transport.callTool("repotory_notes_read", { id: draft.id }));
        }
        if (!detail) {
          this.post({
            type: "editorError",
            turnId,
            cardType,
            cardId,
            message: "Saved, but reading the note back failed — reopen it to see the result.",
          });
          return;
        }
        if (draft.project_id && detail.project_id && draft.project_id !== detail.project_id) {
          try {
            await this.moveNoteViaRpc(draft.id, draft.project_id);
            detail = { ...detail, project_id: draft.project_id };
          } catch (err) {
            this.post({
              type: "editorError",
              turnId,
              cardType,
              cardId,
              message: `Fields saved, but moving the note failed: ${
                err instanceof Error ? err.message : String(err)
              }`,
            });
            return;
          }
        }
        if (turn) {
          const card = this.findCard(turn, cardType, cardId);
          if (card) {
            card.title = detail.title;
            card.detail = detail;
          }
          this.post({ type: "turn", turn });
        }
        this.post({ type: "saved", turnId, cardType, cardId, detail });
        return;
      }

      const createdText = await this.transport.callTool("repotory_notes_create", {
        project_id: draft.project_id,
        title: draft.title,
        content: draft.content,
        tags: draft.tags,
        category: draft.kind,
      });
      const created = parseNoteRead(createdText);
      if (!created) {
        this.post({
          type: "editorError",
          turnId,
          cardType,
          cardId,
          message: "Created, but reading the note back failed — search for it to see the result.",
        });
        return;
      }
      if (turn) {
        turn.cards = [
          ...(turn.cards ?? []),
          { type: "note", id: created.id, project_id: created.project_id, title: created.title, snippet: "" },
        ];
        this.post({ type: "turn", turn });
      }
      this.post({ type: "created", turnId, cardType: "note", cardId: created.id, detail: created });
    } catch (err) {
      this.post({
        type: "editorError",
        turnId,
        cardType,
        cardId,
        message: `Save failed: ${err instanceof Error ? err.message : String(err)}`,
      });
    }
  }

  /**
   * Move a note to another project over the HTTP RPC bridge.
   *
   * The MCP surface has no move tool on purpose (MoveNote is registered
   * desktop-only: re-filing knowledge is a human decision an agent must not
   * make), and the IDE panel is a human-driven client.
   */
  private async moveNoteViaRpc(noteId: number, projectId: number): Promise<void> {
    const response = (await this.transport.rpc("MoveNote", [noteId, projectId])) as {
      error?: string;
    } | null;
    if (response?.error) throw new Error(response.error);
  }

  private announce(
    level: "info" | "warn" | "error",
    message: string,
    action?: { label: string; target: "provider" | "startServer" },
  ): void {
    this.post({ type: "announce", level, message, action });
  }
}

// ------------------------------------------------------------------ helpers

/** The message of an unknown thrown value. */
function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

/** What an interrupted answer says when its conversation is opened later. */
export const SAVED_PENDING =
  "This answer never arrived — the request was still running when the conversation was saved.";

/**
 * A stored turn, made safe to show.
 *
 * A turn saved while it was waiting has no answer to come back to; showing
 * "Working…" for a request from yesterday would claim work that is not
 * happening.
 */
function restored(turn: Turn): Turn {
  return turn.state === "pending"
    ? { ...turn, state: "error", error: turn.error || SAVED_PENDING }
    : turn;
}

/** The highest turn number in a restored feed, so the next id does not collide. */
function highestTurnNumber(turns: Turn[]): number {
  return turns.reduce((max, t) => Math.max(max, Number(t.id.replace("turn-", "")) || 0), 0);
}

/**
 * A failure of an RPC against the LOCAL service, told in terms of what to do.
 *
 * The settings and the stored key live in the service's database, so reading
 * and saving the provider go through it — and when it is down (the desktop
 * app is closed, which is exactly when people fill in forms) a raw
 * "connect ECONNREFUSED 127.0.0.1:18765" reads like the endpoint is broken.
 * The message names the real cause and what still works without it.
 */
function serviceOfflineHint(error: unknown): string {
  const text = errorText(error);
  if (/ECONNREFUSED|timeout:|invalid JSON|socket hang up|ECONNRESET/i.test(text)) {
    return `${text} — 本地 Cinder 服务不可达。在面板顶部点「启动本地服务」（或命令面板 Cinder: Start Local Service）一键启动，然后重试：读写 provider 设置都经它完成。拉取模型与测试已填值是直连端点，不需要它。`;
  }
  return aiFailureHint(text);
}

/**
 * True when an ask failure is about the model endpoint rather than the data.
 *
 * Only these failures have an action the panel can offer; a dead MCP server or
 * an empty knowledge base must not advertise "configure a provider".
 */
export function needsProvider(error: string | undefined): boolean {
  if (!error) return false;
  return /(AI endpoint|No AI endpoint|not configured|404)/i.test(error);
}

/**
 * A model-endpoint failure, with the one sentence that names the usual cause.
 *
 * A 404 from an OpenAI-compatible gateway is almost always a Base URL shaped
 * like a full endpoint ("…/v1/chat/completions") instead of the server root,
 * and the raw "Not Found" tells the reader nothing about that.
 */
export function aiFailureHint(error: unknown): string {
  const text = errorText(error);
  const throttle = throttleHint(text);
  if (throttle) return throttle;
  // The reader cannot act on "tools/call": name the wait, not the RPC.
  if (/timed out/i.test(text)) {
    return "The answer took too long — the AI endpoint is slow or the service is busy. Retry; if it keeps timing out, check the provider.";
  }
  if (/404/.test(text)) {
    return `${text} — a 404 usually means the Base URL points at a full endpoint. Use the server root instead, e.g. https://api.deepseek.com or http://localhost:1234/v1.`;
  }
  if (/No AI endpoint is configured|not configured/i.test(text)) {
    return `${text} — fill in Base URL and model in the AI provider sheet, then Save.`;
  }
  if (/auth failed|401|403/i.test(text)) {
    return `${text} — check the API key for this endpoint.`;
  }
  return text;
}

/**
 * A 429 is the account's allowance, not the wiring — so it gets its own
 * sentence and the provider's JSON envelope is dropped (it is already logged,
 * and at 300 characters it buries the one fact the reader needs). Which
 * sentence depends on the only actionable difference: a full connection pool
 * clears by itself, a spent free window clears on a schedule, anything else
 * means the plan's quota is gone.
 */
function throttleHint(text: string): string | undefined {
  const status = /AI endpoint returned (\d{3})\b/.exec(text)?.[1];
  const throttled = status === "429" || (/\(429\)/.test(text) && /rate limit/i.test(text));
  if (!throttled) return undefined;
  const lower = text.toLowerCase();
  if (lower.includes("max connections")) {
    return "Rate limited (429) — the endpoint's connection pool is full; retry in a few seconds.";
  }
  if (lower.includes("free") && lower.includes("rate limit")) {
    return "Rate limited (429) — the free plan's window is used up; wait for it to reset, or upgrade the plan.";
  }
  return "Rate limited (429) — wait a moment and retry; if it keeps failing, the plan's quota or concurrency is exhausted.";
}

function toCard(hit: NoteHit): HitCard {
  return {
    type: hit.type ?? "note",
    id: Number(hit.id ?? 0),
    project_id: Number(hit.project_id ?? 0),
    title:
      typeof hit.title === "string" && hit.title
        ? hit.title
        : excerpt(hitText(hit), 40) || `note ${String(hit.id ?? "?")}`,
    snippet: excerpt(hitText(hit), 140),
  };
}

function toWikiCard(page: WikiPageSummary): HitCard {
  return {
    type: "wiki",
    id: Number(page.id ?? 0),
    project_id: Number(page.project_id ?? 0),
    title:
      typeof page.title === "string" && page.title ? page.title : `page ${String(page.id ?? "?")}`,
    snippet: excerpt(typeof page.snippet === "string" ? page.snippet : "", 140),
    pageKind: typeof page.kind === "string" ? page.kind : "",
    slug: typeof page.slug === "string" ? page.slug : "",
  };
}

/**
 * Parse the `repotory_notes_read` tool result into the fields a card shows.
 */
export function parseNoteRead(text: string): Detail | undefined {
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    return undefined;
  }
  const obj = parsed as Record<string, unknown> | null;
  if (!obj || typeof obj !== "object") return undefined;
  const note = (obj.note ?? obj) as Record<string, unknown>;
  const id = Number(note.id ?? 0);
  if (!id) return undefined;
  return {
    type: "note",
    id,
    project_id: Number(note.project_id ?? 0),
    title: typeof note.title === "string" && note.title ? note.title : `note ${id}`,
    body: typeof note.content === "string" ? note.content : "",
    source: "note",
    updated_at: typeof note.updated_at === "string" ? note.updated_at : undefined,
    tags: typeof note.tags === "string" && note.tags ? note.tags : undefined,
    kind: typeof note.kind === "string" && note.kind ? note.kind : undefined,
  };
}
