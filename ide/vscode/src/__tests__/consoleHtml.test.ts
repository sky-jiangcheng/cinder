// The console page's two external contracts: the bundled diagram engine is
// referenced (and allowed by the CSP) when the host provides its URI, and the
// page still renders when it does not (unit tests, a host without the file).
import { strict as assert } from "node:assert";
import { test } from "node:test";
import { consoleHtml } from "../chatConsoleHtml.js";

test("the console loads the bundled diagram engine and allows it in the CSP", () => {
  const html = consoleHtml("nonce123", "https://file+.vscode-cdn.net/media/mermaid.min.js", "https://*.vscode-cdn.net");
  assert.match(html, /<script src="https:\/\/file\+\.vscode-cdn\.net\/media\/mermaid\.min\.js"><\/script>/);
  assert.match(html, /script-src 'nonce-nonce123' https:\/\/\*\.vscode-cdn\.net;/);
  // The blocks themselves are diagram nodes, not a "source card".
  assert.match(html, /'<div class="mermaid">'/);
});

test("without an engine URI the page still renders, minus the diagrams", () => {
  const html = consoleHtml("nonce123");
  assert.doesNotMatch(html, /mermaid\.min\.js/);
  assert.match(html, /script-src 'nonce-nonce123';/);
});

// The composer tells the reader whether the next question continues this
// conversation. It is the only signal that the model saw the earlier turns —
// and after "New conversation" the wording has to go back to a first question.
test("the composer says a follow-up continues the conversation", () => {
  const html = consoleHtml("nonce123");
  assert.match(html, /function hasContext\(\)/);
  assert.match(html, /Ask a follow-up…/);
  assert.match(html, /the earlier questions and answers are sent with your next one/);
  // Both "new conversation" entries promise a fresh context, since that is now
  // a real thing to lose.
  assert.match(html, /id="conv-new"[^>]*title="New conversation — starts fresh/);
  assert.match(html, /id="history-new"[^>]*title="[^"]*starts without earlier turns/);
});
