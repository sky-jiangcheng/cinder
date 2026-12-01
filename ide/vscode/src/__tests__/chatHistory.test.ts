// Unit tests for the local conversation history (chatHistory.ts).
//
// The store is a file, so these run against a real one in a temp directory:
// the two behaviours worth pinning — the newest-first cap and the "one bad
// entry must not lose the file" rule — only exist on disk.
import { strict as assert } from "node:assert";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, test } from "node:test";
import {
  ChatHistoryStore,
  conversationMatches,
  conversationTitle,
} from "../chatHistory.js";
import type { SavedConversation, Turn } from "../chatTypes.js";

const roots: string[] = [];

async function store(): Promise<ChatHistoryStore> {
  const dir = await mkdtemp(join(tmpdir(), "cinder-history-"));
  roots.push(dir);
  return new ChatHistoryStore(join(dir, "nested", "chat-history.json"));
}

after(async () => {
  for (const dir of roots) await rm(dir, { recursive: true, force: true });
});

function turn(query: string, answer = "an answer"): Turn {
  return { id: "turn-1", mode: "ask", query, state: "done", answer };
}

function conversation(id: string, updatedAt: number, turns = [turn("q")], title = "t"): SavedConversation {
  return { id, title, updatedAt, turns };
}

test("a saved conversation comes back, newest first", async () => {
  const history = await store();
  await history.upsert(conversation("c-1", 100, [turn("older")], "older"));
  await history.upsert(conversation("c-2", 200, [turn("newer")], "newer"));

  const all = await history.all();
  assert.deepEqual(all.map((c) => c.id), ["c-2", "c-1"]);
  assert.equal(all[1]?.turns[0]?.query, "older");
});

test("saving the same id replaces it instead of appending", async () => {
  const history = await store();
  await history.upsert(conversation("c-1", 100, [turn("first")]));
  await history.upsert(conversation("c-1", 200, [turn("first"), turn("second")]));

  const all = await history.all();
  assert.equal(all.length, 1);
  assert.equal(all[0]?.turns.length, 2);
});

test("the file keeps the newest 50 conversations", async () => {
  const history = await store();
  for (let i = 0; i < ChatHistoryStore.LIMIT + 5; i++) {
    await history.upsert(conversation(`c-${i}`, 1000 + i, [turn(`q${i}`)]));
  }
  const all = await history.all();
  assert.equal(all.length, ChatHistoryStore.LIMIT);
  // The five oldest were dropped, the newest was kept.
  assert.equal(all[0]?.id, `c-${ChatHistoryStore.LIMIT + 4}`);
  assert.equal(all[all.length - 1]?.id, "c-5");
});

test("delete removes one, clear removes all", async () => {
  const history = await store();
  await history.upsert(conversation("c-1", 100));
  await history.upsert(conversation("c-2", 200));
  await history.delete("c-1");
  assert.deepEqual((await history.all()).map((c) => c.id), ["c-2"]);

  await history.clear();
  assert.deepEqual(await history.all(), []);
});

/** A store bounded to a path the test also writes to (for the corrupt cases). */
async function storeAt(): Promise<{ history: ChatHistoryStore; path: string }> {
  const dir = await mkdtemp(join(tmpdir(), "cinder-history-"));
  roots.push(dir);
  const path = join(dir, "chat-history.json");
  return { history: new ChatHistoryStore(path), path };
}

test("one corrupt entry is dropped without losing the rest of the file", async () => {
  const { history, path } = await storeAt();
  // One good entry, one without turns, one without an id.
  await writeFile(
    path,
    JSON.stringify([conversation("c-2", 200, [turn("also kept")]), { id: "broken" }, { title: "no id", turns: [] }]),
    "utf8",
  );

  const all = await history.all();
  assert.deepEqual(all.map((c) => c.id), ["c-2"]);
});

test("an unparseable file reads as an empty history, not a crash", async () => {
  const { history, path } = await storeAt();
  await writeFile(path, "{not json", "utf8");
  assert.deepEqual(await history.all(), []);
});

test("search looks at the turns, not just the title", () => {
  const saved = conversation("c-1", 100, [turn("why 503?", "the gateway retries twice")], "retry budget");
  assert.equal(conversationMatches(saved, ""), true);
  assert.equal(conversationMatches(saved, "retry budget"), true);
  assert.equal(conversationMatches(saved, "gateway"), true);
  assert.equal(conversationMatches(saved, "QUOTA"), false);
});

test("a long question is flattened into a one-line title", () => {
  assert.equal(conversationTitle("  why\n\n  did   the gateway  retry? "), "why did the gateway retry?");
  assert.equal(conversationTitle(""), "Untitled conversation");
  assert.equal(conversationTitle("x".repeat(80)).length, 60);
});
