// Unit tests for the conversation model (chatSession.ts).
//
// The model owns three decisions that the UI cannot make for itself:
//   - which tool a mode talks to;
//   - what the project lock does in that mode (a server-side filter, or a
//     presentation filter the panel has to admit to);
//   - what a failure looks like (a failed turn, not an empty answer).
//
// The transport is faked here: no MCP process, no service, no editor.
import { strict as assert } from "node:assert";
import { test } from "node:test";
import {
  ChatSession,
  SAVED_PENDING,
  aiFailureHint,
  type ConversationHistory,
  type Transport,
} from "../chatSession.js";
import { ASK_HISTORY_TURNS } from "../chatHistory.js";
import type { SavedConversation, ScopeState, Turn, ViewMessage } from "../chatTypes.js";

interface FakeTransport extends Transport {
  calls: Array<{ name: string; args: Record<string, unknown> }>;
  rpcs: Array<{ method: string; args: unknown[] }>;
}

function fakeTransport(
  tools: Record<string, string>,
  project?: { id: number; name: string },
  rpcResults: Record<string, unknown> = {},
  toolFails = false,
): FakeTransport {
  const calls: Array<{ name: string; args: Record<string, unknown> }> = [];
  const rpcs: Array<{ method: string; args: unknown[] }> = [];
  return {
    calls,
    rpcs,
    async callTool(name, args) {
      calls.push({ name, args });
      if (toolFails) throw new Error("repotory-mcp is not running");
      const value = tools[name];
      if (value !== undefined) return value;
      // The workspace resolution (ADR-0062) is synthesised from the same
      // fixture the RPC bridge used to answer with, so a test that locks the
      // panel needs no canned tool text.
      if (name === "repotory_workspace_resolve" && project) {
        return JSON.stringify({ Project: { id: project.id, name: project.name }, Repository: null });
      }
      if (name === "repotory_workspace_resolve") {
        return JSON.stringify({ Project: null, Repository: null });
      }
      throw new Error(`no such tool: ${name}`);
    },
    async rpc(method, args) {
      rpcs.push({ method, args });
      if (method in rpcResults) return rpcResults[method];
      return null;
    },
    serverUrl: () => "http://127.0.0.1:18765",
    workspacePath: () => "/tmp/work",
  };
}

function collector(): { messages: ViewMessage[]; post: (m: ViewMessage) => void } {
  const messages: ViewMessage[] = [];
  return { messages, post: (m) => messages.push(m) };
}

function lastTurn(messages: ViewMessage[]) {
  const turns = messages.filter((m) => m.type === "turn");
  const last = turns[turns.length - 1];
  assert.ok(last && last.type === "turn");
  return last.turn;
}

test("ask mode calls repotory_ask and carries the parsed sources", async () => {
  const transport = fakeTransport({
    repotory_ask: 'Because the gateway retries.\n\nSources:\n[P1] note "retry" (id 3, project Foo)\n',
  });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("why 503?", "ask");
  const turn = lastTurn(messages);
  assert.equal(turn.state, "done");
  assert.equal(turn.answer, "Because the gateway retries.");
  assert.equal(turn.sources?.length, 1);
  assert.equal(transport.calls[0]?.name, "repotory_ask");
});

test("an unparseable source list shows the answer verbatim instead of losing it", async () => {
  const raw = 'Answer.\n\nSources:\n[P1] note "broken (id 3)\n';
  const transport = fakeTransport({ repotory_ask: raw });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("q", "ask");
  const turn = lastTurn(messages);
  assert.equal(turn.state, "done");
  assert.equal(turn.verbatim, true);
  assert.equal(turn.answer, raw);
  assert.equal((turn.sources ?? []).length, 0);
});

test("the tool's text error becomes a failed turn, not an answer", async () => {
  const transport = fakeTransport({ repotory_ask: "error: the AI endpoint refused the request" });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("q", "ask");
  const turn = lastTurn(messages);
  assert.equal(turn.state, "error");
  assert.equal(turn.error, "the AI endpoint refused the request");
});

test("a thrown tool error becomes a failed turn", async () => {
  const transport = fakeTransport({});
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("q", "ask");
  const turn = lastTurn(messages);
  assert.equal(turn.state, "error");
  assert.ok(turn.error);
});

test("notes mode filters by the locked project and says how many were dropped", async () => {
  const hits = JSON.stringify([
    { type: "note", id: 1, project_id: 7, title: "mine", snippet: "s" },
    { type: "note", id: 2, project_id: 9, title: "other", snippet: "s" },
    { type: "note", id: 3, project_id: 7, title: "mine too", snippet: "s" },
  ]);
  const transport = fakeTransport({ repotory_notes_search: hits }, { id: 7, name: "Cinder" });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.refreshScope();
  await session.run("q", "notes");
  const turn = lastTurn(messages);
  assert.equal(turn.state, "done");
  assert.equal(turn.cards?.length, 2);
  assert.ok(turn.scopeNote?.includes("2 of 3"));
  assert.ok(turn.scopeNote?.includes("Cinder"));
});

test("notes mode without a lock keeps every hit and says nothing about scope", async () => {
  const hits = JSON.stringify([{ type: "note", id: 1, project_id: 9, title: "other", snippet: "s" }]);
  const transport = fakeTransport({ repotory_notes_search: hits });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("q", "notes");
  const turn = lastTurn(messages);
  assert.equal(turn.cards?.length, 1);
  assert.equal(turn.scopeNote, undefined);
});

test("pages mode passes the project id to the tool — the filter is server-side", async () => {
  const transport = fakeTransport(
    { repotory_wiki_search: '[{"id":1,"slug":"s","title":"P","kind":"concept","project_id":7}]' },
    { id: 7, name: "Cinder" },
  );
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.refreshScope();
  await session.run("q", "pages");
  const call = transport.calls.find((c) => c.name === "repotory_wiki_search");
  assert.equal(call?.args.project_id, 7);
  const turn = lastTurn(messages);
  assert.equal(turn.cards?.length, 1);
});

test("ask mode passes the project id to the tool too", async () => {
  const transport = fakeTransport({ repotory_ask: "no evidence" }, { id: 7, name: "Cinder" });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.refreshScope();
  await session.run("q", "ask");
  const call = transport.calls.find((c) => c.name === "repotory_ask");
  assert.equal(call?.args.project_id, 7);
});

test("unlocking drops the project id from the calls", async () => {
  const transport = fakeTransport({ repotory_ask: "no evidence" }, { id: 7, name: "Cinder" });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.refreshScope();
  await session.handle({ type: "scopeToggle" });
  const scope: ScopeState = session.currentScope();
  assert.equal(scope.locked, false);
  await session.run("q", "ask");
  const call = transport.calls.find((c) => c.name === "repotory_ask");
  assert.equal(call?.args.project_id, undefined);
});

test("a workspace that resolves to no project leaves the panel unlocked", async () => {
  const transport = fakeTransport({ repotory_ask: "no evidence" });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.refreshScope();
  const scope = session.currentScope();
  assert.equal(scope.projectId, 0);
  assert.equal(scope.locked, false);
});

test("turns accumulate — the panel is a history, not a result slot", async () => {
  const transport = fakeTransport({ repotory_ask: "one" });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("first", "ask");
  await session.run("second", "ask");
  const turns = messages.filter((m) => m.type === "turn");
  assert.ok(turns.length >= 4);
  const ids = new Set(
    turns.map((m) => (m.type === "turn" ? m.turn.id : "")),
  );
  assert.equal(ids.size, 2);
});

test("an empty answer says so instead of showing nothing", async () => {
  const transport = fakeTransport({ repotory_ask: "" });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("q", "ask");
  const turn = lastTurn(messages);
  assert.equal(turn.state, "done");
  assert.equal(turn.answer, "The service returned an empty answer.");
});

test("a todo card shows its excerpt, not the note that shares its id", async () => {
  // Notes and todos are separate id sequences (ADR-0032): a turn can hold a
  // note 12 and a todo 12. Reading the todo by id would answer about the
  // note, so the todo keeps its excerpt and asks for nothing.
  const hits = JSON.stringify([
    { type: "note", id: 12, project_id: 7, title: "the note", snippet: "note excerpt" },
    { type: "todo", id: 12, project_id: 7, title: "the todo", snippet: "todo excerpt" },
  ]);
  const transport = fakeTransport({
    repotory_notes_search: hits,
    repotory_notes_read: '{"id":12,"project_id":7,"title":"the note","content":"the note body"}',
  });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("q", "notes");
  await session.handle({ type: "expandCard", turnId: "turn-1", cardType: "todo", cardId: 12 });
  const turn = lastTurn(messages);
  const todo = turn.cards?.find((c) => c.type === "todo");
  assert.equal(todo?.detail?.source, "snippet");
  assert.equal(todo?.detail?.body, "todo excerpt");
  // The note with the same id was never read on the todo's behalf.
  assert.equal(transport.calls.some((c) => c.name === "repotory_notes_read"), false);
});

test("a note card with the same id as a todo still reads the note", async () => {
  const hits = JSON.stringify([
    { type: "note", id: 12, project_id: 7, title: "the note", snippet: "note excerpt" },
    { type: "todo", id: 12, project_id: 7, title: "the todo", snippet: "todo excerpt" },
  ]);
  const transport = fakeTransport({
    repotory_notes_search: hits,
    repotory_notes_read: '{"id":12,"project_id":7,"title":"the note","content":"the note body"}',
  });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("q", "notes");
  await session.handle({ type: "expandCard", turnId: "turn-1", cardType: "note", cardId: 12 });
  const turn = lastTurn(messages);
  const note = turn.cards?.find((c) => c.type === "note");
  assert.equal(note?.detail?.source, "note");
  assert.equal(note?.detail?.body, "the note body");
});

// ------------------------------------------------------- project recognition
//
// The workspace resolving to no project used to be a dead end: the chip was
// disabled and the reader was told to go scan the project somewhere else.
// The candidates ARE the next step (ADR-0044 decision 6).

test("an unresolved workspace sends the candidate projects to the panel", async () => {
  const resolution = JSON.stringify({
    Project: null,
    Repository: null,
    Candidates: [
      { id: 12, name: "CBiPay" },
      { id: 19, name: "CBiPay-Other" },
    ],
  });
  const transport = fakeTransport({ repotory_workspace_resolve: resolution });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.refreshScope();
  const sent = messages.filter((m) => m.type === "projectCandidates");
  assert.equal(sent.length, 1);
  assert.deepEqual(
    sent[0] && sent[0].type === "projectCandidates" ? sent[0].candidates : [],
    [
      { id: 12, name: "CBiPay" },
      { id: 19, name: "CBiPay-Other" },
    ],
  );
});

test("an unreachable MCP channel says so instead of pretending the panel is scoped", async () => {
  const transport = fakeTransport({}, undefined, {}, true);
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.refreshScope();
  assert.equal(session.currentScope().projectId, 0);
  // ADR-0062: the project lock runs over MCP, so the banner names the MCP
  // channel — not a local service that is no longer the lock's transport.
  const warned = [...messages].reverse().find((m) => m.type === "announce");
  assert.ok(warned && warned.type === "announce");
  assert.equal(warned.level, "warn");
  assert.equal(
    warned.message,
    "The Cinder MCP channel is not reachable — the project lock needs it, so the panel searches across all projects.",
  );
});

test("the project lock resolves through the MCP tool, not the HTTP bridge", async () => {
  const transport = fakeTransport({}, { id: 7, name: "Cinder" });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.refreshScope();
  const call = transport.calls.find((c) => c.name === "repotory_workspace_resolve");
  assert.ok(call, "the workspace must resolve through the MCP tool");
  assert.deepEqual(call.args, { path: "/tmp/work" });
  assert.equal(session.currentScope().projectId, 7);
  assert.equal(session.currentScope().locked, true);
  assert.ok(messages.some((m) => m.type === "scope"));
});

test("picking a project files the workspace under it and resolves again", async () => {
  const resolution = JSON.stringify({
    Project: null,
    Repository: null,
    Candidates: [{ id: 12, name: "CBiPay" }],
  });
  const transport = fakeTransport({ repotory_workspace_resolve: resolution });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.handle({ type: "pickProject", projectId: 12 });
  const bind = transport.rpcs.find((r) => r.method === "BindWorkspaceToProject");
  assert.ok(bind, "the workspace must be bound through the binding");
  assert.deepEqual(bind.args, ["/tmp/work", 12]);
  // The scope is re-resolved after the binding, so the panel locks itself.
  assert.ok(transport.calls.some((c) => c.name === "repotory_workspace_resolve"));
  assert.ok(messages.some((m) => m.type === "scope"));
});

// -------------------------------------------------- the AI provider (ADR-0063)
//
// The provider settings live in the service and are read/written over MCP
// since the config pair became catalogue-covered: an IDE-only user (no
// desktop, no server) can now configure an endpoint.

test("the provider settings are read over the MCP config tool", async () => {
  const get = JSON.stringify({
    config: { ai_chat_base_url: "http://127.0.0.1:1234/v1", ai_chat_model: "qwen3", ai_chat_api_key: "********" },
    scan_roots: [],
  });
  const transport = fakeTransport({ repotory_config_get: get });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.handle({ type: "providerLoad" });
  const call = transport.calls.find((c) => c.name === "repotory_config_get");
  assert.ok(call, "the provider settings must be read over the MCP tool");
  const state = messages.find((m) => m.type === "providerState");
  assert.ok(state && state.type === "providerState");
  assert.equal(state.baseUrl, "http://127.0.0.1:1234/v1");
  assert.equal(state.model, "qwen3");
  assert.equal(state.hasKey, true);
});

test("saving the provider writes each key over the MCP config tool", async () => {
  const transport = fakeTransport({
    "repotory_config_get": JSON.stringify({
      config: { ai_chat_base_url: "http://127.0.0.1:1234/v1", ai_chat_model: "qwen3" },
      scan_roots: [],
    }),
    "repotory_config_update": JSON.stringify({ key: "ai_chat_base_url", value: "http://h/v1" }),
  });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.handle({
    type: "providerSave",
    baseUrl: "http://h/v1",
    model: "qwen3",
    apiKey: "",
  });
  const writes = transport.calls.filter((c) => c.name === "repotory_config_update");
  assert.deepEqual(
    writes.map((w) => [w.args.key, w.args.value]),
    [
      ["ai_chat_base_url", "http://h/v1"],
      ["ai_chat_model", "qwen3"],
    ],
  );
  const result = messages.find((m) => m.type === "providerResult");
  assert.ok(result && result.type === "providerResult");
  assert.equal(result.ok, true);
});

test("a rejected config write surfaces as a failed save, not a success", async () => {
  const transport = fakeTransport({
    "repotory_config_update": "error: unknown config key: nope",
  });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.handle({ type: "providerSave", baseUrl: "http://h/v1", model: "m", apiKey: "" });
  const result = messages.find((m) => m.type === "providerResult");
  assert.ok(result && result.type === "providerResult");
  assert.equal(result.ok, false);
  assert.match(result.message, /unknown config key/);
});

test("a 429 is said in one sentence, not as the provider's envelope", () => {
  const hint = aiFailureHint(
    'AI endpoint returned 429: {"error":{"message":"***.RateLimitError: OpenAIException - max connections reached: 666","code":"429"}}',
  );
  assert.match(hint, /connection pool is full/);
  assert.doesNotMatch(hint, /RateLimitError|666/);
});

test("a spent free window says what to wait for", () => {
  const hint = aiFailureHint(
    'AI endpoint returned 429: {"error":{"message":"You\'ve reached the API rate limit for free users. Upgrade to an Agent Plan"}}',
  );
  assert.match(hint, /free plan's window is used up/);
  assert.doesNotMatch(hint, /Agent Plan/);
});

test("a failed turn reports in the feed, not again in the bar", async () => {
  const transport = fakeTransport({}, undefined, {}, true);
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("why?", "ask");
  assert.equal(lastTurn(messages).state, "error");
  assert.equal(messages.filter((m) => m.type === "announce").length, 0);
});

// ------------------------------------------------------- the local history
//
// The store is faked here: what matters to the session is WHEN it saves, what
// it drops from a saved turn, and that nothing is deleted without a yes.

interface FakeHistory extends ConversationHistory {
  conversations: SavedConversation[];
  cleared: number;
}

function fakeHistory(seed: SavedConversation[] = []): FakeHistory {
  const history: FakeHistory = {
    conversations: [...seed],
    cleared: 0,
    async all() {
      return [...history.conversations].sort((a, b) => b.updatedAt - a.updatedAt);
    },
    async upsert(conversation) {
      history.conversations = history.conversations.filter((c) => c.id !== conversation.id);
      history.conversations.push(conversation);
    },
    async delete(id) {
      history.conversations = history.conversations.filter((c) => c.id !== id);
    },
    async clear() {
      history.cleared += 1;
      history.conversations = [];
    },
  };
  return history;
}

function conversation(turns: Turn[], title = "why 503?"): SavedConversation {
  return { id: "c-1", title, updatedAt: Date.now(), turns };
}

test("a finished turn is saved, and the saved card carries no body", async () => {
  const hits = JSON.stringify([
    { type: "note", id: 1, project_id: 7, title: "mine", snippet: "s" },
  ]);
  const transport = fakeTransport({
    repotory_notes_search: hits,
    repotory_notes_read: JSON.stringify({ id: 1, project_id: 7, title: "mine", content: "full body" }),
  });
  const history = fakeHistory();
  const { messages, post } = collector();
  const session = new ChatSession(transport, post, history);
  await session.run("where is it?", "notes");
  await session.handle({ type: "expandCard", turnId: "turn-1", cardType: "note", cardId: 1 });
  assert.equal(lastTurn(messages).cards?.[0]?.detail?.body, "full body");

  await session.newConversation();

  assert.equal(history.conversations.length, 1);
  const saved = history.conversations[0]!;
  assert.equal(saved.title, "where is it?");
  assert.equal(saved.turns.length, 1);
  // The body is fetched again when the card is opened: a copy frozen at save
  // time would go stale without saying so.
  assert.equal(saved.turns[0]?.cards?.[0]?.detail, undefined);
  assert.equal(saved.turns[0]?.cards?.[0]?.snippet, "s");
});

test("new conversation saves the one on screen and empties the feed", async () => {
  const transport = fakeTransport({ repotory_ask: "answer\n\nSources:\n" });
  const history = fakeHistory();
  const { messages, post } = collector();
  const session = new ChatSession(transport, post, history);
  await session.run("q", "ask");
  await session.newConversation();

  assert.equal(history.conversations.length, 1);
  const reset = messages.filter((m) => m.type === "conversation").pop();
  assert.ok(reset && reset.type === "conversation");
  assert.equal(reset.turns.length, 0);
  assert.match(reset.conversationId, /^c-/);
});

test("opening a conversation shows its turns and marks them safe to read", async () => {
  const history = fakeHistory([
    conversation([
      { id: "turn-1", mode: "ask", query: "first", state: "done", answer: "one" },
      { id: "turn-2", mode: "ask", query: "second", state: "pending" },
    ]),
  ]);
  const transport = fakeTransport({});
  const { messages, post } = collector();
  const session = new ChatSession(transport, post, history);
  await session.openConversation("c-1");

  const shown = messages.filter((m) => m.type === "conversation").pop();
  assert.ok(shown && shown.type === "conversation");
  assert.equal(shown.turns.length, 2);
  assert.equal(shown.turns[0]?.answer, "one");
  // A request that never came back is a failure, not "Working…" forever.
  assert.equal(shown.turns[1]?.state, "error");
  assert.equal(shown.turns[1]?.error, SAVED_PENDING);
  const list = messages.filter((m) => m.type === "history").pop();
  assert.ok(list && list.type === "history");
  assert.equal(list.currentId, "c-1");
});

test("history search is answered by the host, over titles AND answers", async () => {
  const history = fakeHistory([
    conversation([{ id: "turn-1", mode: "ask", query: "unrelated", state: "done", answer: "the gateway retries" }]),
    conversation([{ id: "turn-1", mode: "ask", query: "retry budget", state: "done", answer: "raised" }], "retry budget"),
  ]);
  history.conversations[1]!.id = "c-2";
  const transport = fakeTransport({});
  const { messages, post } = collector();
  const session = new ChatSession(transport, post, history);
  await session.handle({ type: "historyLoad", needle: "gateway" });

  const list = messages.filter((m) => m.type === "history").pop();
  assert.ok(list && list.type === "history");
  assert.equal(list.conversations.length, 1);
  assert.equal(list.conversations[0]?.id, "c-1");
});

test("nothing is deleted without a yes", async () => {
  const history = fakeHistory([conversation([{ id: "turn-1", mode: "ask", query: "q", state: "done" }])]);
  const transport = fakeTransport({});
  const { post } = collector();

  const silent = new ChatSession(transport, post, history);
  await silent.deleteConversation("c-1");
  assert.equal(history.conversations.length, 1, "no confirm port means no consent");

  transport.confirm = async () => false;
  const refused = new ChatSession(transport, post, history);
  await refused.deleteConversation("c-1");
  assert.equal(history.conversations.length, 1);

  transport.confirm = async () => true;
  const agreed = new ChatSession(transport, post, history);
  await agreed.deleteConversation("c-1");
  assert.equal(history.conversations.length, 0);
});

test("clearing the history says how much it removes and keeps the feed", async () => {
  const history = fakeHistory([
    conversation([{ id: "turn-1", mode: "ask", query: "one", state: "done" }]),
    conversation([{ id: "turn-1", mode: "ask", query: "two", state: "done" }], "two"),
  ]);
  const transport = fakeTransport({});
  const { messages, post } = collector();
  const session = new ChatSession(transport, post, history);
  let asked = "";
  transport.confirm = async (message) => {
    asked = message;
    return true;
  };
  await session.clearHistory();
  assert.match(asked, /all 2 saved conversations/);
  assert.equal(history.cleared, 1);
  // The feed is not the history: what is on screen stays, and is saved again
  // by the next question.
  assert.equal(messages.filter((m) => m.type === "conversation").length, 0);
});

// ------------------------------------------------- the conversation continues
//
// A follow-up only works if the earlier exchange is IN THE REQUEST. These pin
// what travels, what does not, and when the panel stops claiming continuity.

/** The history argument of the nth repotory_ask call. */
function askHistoryArg(transport: FakeTransport, n = 0): Array<{ question: string; answer: string }> | undefined {
  const asks = transport.calls.filter((c) => c.name === "repotory_ask");
  return asks[n]?.args.history as Array<{ question: string; answer: string }> | undefined;
}

test("the second question carries the first exchange", async () => {
  const transport = fakeTransport({ repotory_ask: "an answer\n\nSources:\n" });
  const { post } = collector();
  const session = new ChatSession(transport, post);

  await session.run("why 503?", "ask");
  assert.equal(askHistoryArg(transport, 0), undefined, "a first question has nothing to continue");

  await session.run("and staging?", "ask");
  const history = askHistoryArg(transport, 1);
  assert.deepEqual(history, [{ question: "why 503?", answer: "an answer" }]);
});

test("a failed turn is not retold as context", async () => {
  const transport = fakeTransport({});
  transport.callTool = async (name: string, args: Record<string, unknown>) => {
    transport.calls.push({ name, args });
    throw new Error("AI endpoint returned 500");
  };
  const { post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("first", "ask");
  transport.callTool = async (name: string, args: Record<string, unknown>) => {
    transport.calls.push({ name, args });
    return "fine\n\nSources:\n";
  };
  await session.run("second", "ask");
  // The failure has no answer half; sending it would put two user messages in a
  // row, which some providers reject outright.
  assert.equal(askHistoryArg(transport, 1), undefined);
});

test("notes and pages turns are not model context", async () => {
  const transport = fakeTransport({
    repotory_notes_search: JSON.stringify([{ type: "note", id: 1, project_id: 7, title: "t", snippet: "s" }]),
    repotory_ask: "answer\n\nSources:\n",
  });
  const { post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("find the note", "notes");
  await session.run("why 503?", "ask");
  assert.equal(askHistoryArg(transport, 0), undefined, "a search result is not something the model said");
});

test("history is the most recent turns, capped", async () => {
  const transport = fakeTransport({ repotory_ask: "answer\n\nSources:\n" });
  const { post } = collector();
  const session = new ChatSession(transport, post);
  for (let i = 1; i <= ASK_HISTORY_TURNS + 3; i++) await session.run(`q${i}`, "ask");
  const history = askHistoryArg(transport, ASK_HISTORY_TURNS + 2) ?? [];
  assert.equal(history.length, ASK_HISTORY_TURNS);
  assert.equal(history[history.length - 1]?.question, `q${ASK_HISTORY_TURNS + 2}`, "the newest turn is the neighbour");
  assert.equal(history[0]?.question, "q3", "the OLDEST turns are the ones dropped");
});

test("a new conversation starts without context", async () => {
  const transport = fakeTransport({ repotory_ask: "answer\n\nSources:\n" });
  const { post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("why 503?", "ask");
  await session.newConversation();
  await session.run("unrelated", "ask");
  assert.equal(askHistoryArg(transport, 1), undefined);
});

test("a labelled keyword fallback is not retold as a model answer", async () => {
  const fallback =
    "No AI endpoint is configured, so this is a keyword match list, NOT an answer:\n\n[note] retry policy\n";
  const transport = fakeTransport({ repotory_ask: fallback });
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("retry budget", "ask");
  // The panel still shows it (a warning + the matches), but the next request
  // must not be told the model said this.
  assert.match(lastTurn(messages).answer ?? "", /NOT an answer/);
  transport.callTool = async (name: string, args: Record<string, unknown>) => {
    transport.calls.push({ name, args });
    return "a real answer\n\nSources:\n";
  };
  await session.run("why 503?", "ask");
  assert.equal(askHistoryArg(transport, 1), undefined);
});

// --------------------------------------------------------------- streaming

/**
 * A transport that streams the ask answer and records cancellations.
 *
 * `callToolTracked` emits the given deltas through the callback, hands the
 * request id to `onStart` before awaiting, and resolves with the full answer —
 * exactly what the real MCP client does for a streaming ask.
 */
function streamingTransport(
  answer: string,
  deltas: string[],
): { transport: Transport; cancelled: number[]; started: number[] } {
  const cancelled: number[] = [];
  const started: number[] = [];
  const transport: Transport = {
    async callTool() {
      return answer;
    },
    async callToolTracked(_name, _args, onDelta, onStart) {
      onStart(1);
      started.push(1);
      for (const d of deltas) onDelta(d);
      return { id: 1, text: answer };
    },
    cancelRequest(id) {
      cancelled.push(id);
    },
    async rpc() {
      return null;
    },
    serverUrl: () => "http://127.0.0.1:18765",
    workspacePath: () => "/tmp/work",
  };
  return { transport, cancelled, started };
}

test("the ask answer streams as deltas and settles with the full answer", async () => {
  const { transport } = streamingTransport("hello world\n\nSources:\n", ["hello", " world"]);
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("q", "ask");

  const deltas = messages.filter((m) => m.type === "askDelta");
  assert.equal(deltas.length, 2, "each delta is forwarded to the panel");
  assert.deepEqual(
    deltas.map((d) => (d as { turnId: string; delta: string }).delta),
    ["hello", " world"],
  );
  const settled = lastTurn(messages);
  assert.equal(settled.state, "done");
  assert.equal(settled.answer, "hello world");
});

test("the streaming request id is handed out before the call settles", async () => {
  const { transport, started } = streamingTransport("a\n\nSources:\n", ["a"]);
  const { post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("q", "ask");
  // The id must exist while the call is running, not only after it resolves —
  // a cancellation sent in between would find nothing to address.
  assert.deepEqual(started, [1]);
});

test("a cancelled ask settles as stopped, not as an error", async () => {
  const { transport, cancelled } = streamingTransport("partial", ["partial"]);
  // The server honours the cancellation by failing the request, but only once
  // it is asked to stop — hold the call open until cancelTurn reaches it.
  let release!: () => void;
  const gate = new Promise<void>((r) => {
    release = r;
  });
  transport.callToolTracked = async (_name, _args, onDelta, onStart) => {
    onStart(7);
    onDelta("partial");
    await gate;
    throw new Error("the request was cancelled");
  };
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  const pending = session.run("q", "ask");
  // Let the request reach its in-flight state, then stop it.
  await new Promise((r) => setTimeout(r, 10));
  await session.cancelTurn("turn-1");
  release();
  await pending;

  assert.deepEqual(cancelled, [7], "the exact in-flight request is cancelled");
  const settled = lastTurn(messages);
  assert.equal(settled.cancelled, true, "a stop is not a failure");
  assert.equal(settled.state, "done");
  assert.equal(settled.answer, "partial", "what streamed in is kept");
  assert.equal(settled.error, undefined);
});

test("retry re-asks the failed question as a new turn", async () => {
  let fail = true;
  const transport: Transport = {
    async callTool(name) {
      if (fail) throw new Error("endpoint down");
      return "answer\n\nSources:\n";
    },
    async rpc() {
      return null;
    },
    serverUrl: () => "http://127.0.0.1:18765",
    workspacePath: () => "/tmp/work",
  };
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("q", "ask");
  assert.equal(lastTurn(messages).state, "error");

  fail = false;
  await session.reaskTurn("turn-1");
  // Each run posts the pending turn and then its settled turn, so the retry
  // adds two more messages; the failed attempt stays in the feed behind it.
  const turns = messages.filter((m) => m.type === "turn");
  assert.equal(turns.length, 4, "the retry joins as its own turn, the failure stays");
  const settled = turns[3]!.turn;
  assert.equal(settled.query, "q", "the retry asks the same question");
  assert.equal(settled.state, "done");
});

test("a routed re-ask appends the tool-family nudge to the question", async () => {
  const transport: Transport = {
    async callTool() {
      return "an answer";
    },
    async rpc() {
      return null;
    },
    serverUrl: () => "http://127.0.0.1:18765",
    workspacePath: () => "/tmp/work",
  };
  const { messages, post } = collector();
  const session = new ChatSession(transport, post);
  await session.run("original question", "ask");
  await session.reaskRouted("turn-1", "code");
  // The routed re-ask joins as its own turn; the previous one stays behind it.
  const turns = messages.filter((m) => m.type === "turn");
  const reasked = turns[turns.length - 1]!.turn;
  assert.ok(reasked.query.startsWith("original question"), "the original question is kept");
  assert.match(reasked.query, /grep_code/, "the read-source route names its tools");
  assert.match(reasked.query, /read_source_file/, "the read-source route names its tools");

  const { messages: messages2, post: post2 } = collector();
  const session2 = new ChatSession(transport, post2);
  await session2.run("stats question", "ask");
  await session2.reaskRouted("turn-1", "stats");
  const statsTurns = messages2.filter((m) => m.type === "turn");
  const statsReasked = statsTurns[statsTurns.length - 1]!.turn;
  assert.match(statsReasked.query, /query_daily_stats/, "the stats route names its tool");
  assert.match(statsReasked.query, /list_projects/, "the stats route names its tool");
});
