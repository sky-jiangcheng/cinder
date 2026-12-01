// Render the chat console outside VS Code, so the webview can be looked at.
//
// The panel is a few hundred lines of script inside a webview: no unit test
// can reach it, and "it compiles" is not "it renders". This harness writes a
// standalone HTML file with the SAME markup and script the extension ships,
// plus a stub `acquireVsCodeApi` that feeds it a plausible conversation.
//
//   npm run compile && node scripts/preview-console.mjs [out.html]
//
// The stub is deliberately dumb: it answers `init` with a few turns and
// records every message the panel sends, so the wiring can be read off the
// page (the recorded messages land in the browser console).
import { writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { consoleHtml } from "../out/chatConsoleHtml.js";

const nonce = "previewpreviewpreviewpreview";
const out = resolve(process.argv[2] ?? "/tmp/repotory-console-preview.html");

const turns = [
  {
    id: "turn-1",
    mode: "ask",
    query: "why do we retry on 503?",
    state: "done",
    answer:
      "The gateway retries a 503 because the upstream pod may still be rolling out. " +
      "The retry lives in `pay-gateway`, not in the client: the client only sees the 503.",
    sources: [
      { ref: "P1", type: "page", title: "Retry policy", id: 42, slug: "retry-policy", project: "CBiPay" },
      { ref: "N3", type: "note", title: "503 notes", id: 7, project: "CBiPay" },
    ],
  },
  {
    id: "turn-2",
    mode: "notes",
    query: "deploy hook",
    state: "done",
    cards: [
      {
        type: "note",
        id: 12,
        project_id: 4,
        title: "Deploy hook runs on the merge queue",
        snippet: "The hook is wired to the merge queue, not to the branch build…",
      },
      { type: "todo", id: 19, project_id: 4, title: "Move the deploy hook to CI", snippet: "…" },
    ],
    scopeNote:
      "Locked to CBiPay: 2 of 5 matches shown. The notes tool has no project filter, so the panel filtered the list.",
  },
  {
    id: "turn-3",
    mode: "pages",
    query: "ADR-0021",
    state: "done",
    cards: [
      {
        type: "wiki",
        id: 45,
        project_id: 0,
        title: "ADR-0021: Note editing is approval-gated",
        snippet: "Approved 2026-10-02 · concept",
        pageKind: "concept",
        slug: "adr-0021",
      },
    ],
    scopeNote: "Scoped to CBiPay — that project's pages and the global ones.",
  },
];

const stub = `
window.__posted = [];
window.acquireVsCodeApi = function () {
  return {
    postMessage: function (msg) {
      window.__posted.push(msg);
      console.log('panel ->', JSON.stringify(msg));
    },
    getState: function () { return undefined; },
    setState: function () {},
  };
};
`;

const html = consoleHtml(nonce)
  // The stub has to exist BEFORE the panel's script runs, and the CSP only
  // allows the nonce — so it carries the same one.
  .replace(
    `<script nonce="${nonce}">`,
    `<script nonce="${nonce}">${stub}</script>\n<script nonce="${nonce}">`,
  )
  .replace(
    "</body>",
    `<script nonce="${nonce}">
  window.addEventListener('load', function () {
    var api = { type: 'init', mode: 'ask', scope: { projectId: 4, projectName: 'CBiPay', repository: 'pay-common', locked: true }, turns: ${JSON.stringify(turns)} };
    window.postMessage(api, '*');
    // The history sheet and the provider sheet are the two surfaces the panel
    // review asked for; both are empty unless the stub feeds them.
    window.postMessage({
      type: 'sharedState',
      threads: [
        { id: 't-1', title: 'Retry budget review', path: '/work/CBiPay', createdAt: '2026-11-09T09:00:00Z', updatedAt: '2026-11-09T10:20:00Z' },
        { id: 't-2', title: 'Deploy hook migration', path: '/work/CBiPay', createdAt: '2026-11-08T09:00:00Z', updatedAt: '2026-11-08T15:40:00Z' }
      ],
      threadId: null,
      turns: ${JSON.stringify(turns)},
      busy: false,
      problem: null
    }, '*');
    setTimeout(function () {
      window.postMessage({ type: 'announce', level: 'warn', message: 'The local Cinder service is not reachable at http://127.0.0.1:18765 — the project lock needs it, so the panel searches across all projects.' }, '*');
    window.postMessage({
      type: 'history',
      currentId: 'c-3f2a91bd',
      conversations: [
        { id: 'c-3f2a91bd', title: 'why do we retry on 503?', updatedAt: Date.now() - 4 * 60 * 1000, turns: 3 },
        { id: 'c-77c1e40a', title: 'deploy hook 什么时候跑', updatedAt: Date.now() - 3 * 60 * 60 * 1000, turns: 1 },
        { id: 'c-90ab12cd', title: 'ADR-0021 的审批门是什么', updatedAt: Date.now() - 26 * 60 * 60 * 1000, turns: 2 },
        { id: 'c-5d6e7f80', title: 'pay-common 的退款链路', updatedAt: Date.now() - 9 * 24 * 60 * 60 * 1000, turns: 6 }
      ]
    }, '*');
    }, 50);
    setTimeout(function () {
      window.postMessage({
        type: 'announce', level: 'error',
        message: 'AI endpoint returned 404 — a 404 usually means the Base URL points at a full endpoint. Use the server root instead, e.g. https://api.deepseek.com or http://localhost:1234/v1.',
        action: { label: 'Configure AI provider', target: 'provider' }
      }, '*');
    }, 120);
    // OPEN_SHEET=history|provider renders the sheet instead of the feed: a
    // sheet is a whole page and a screenshot of the feed never shows it.
    var sheet = ${JSON.stringify(process.env.OPEN_SHEET || "")};
    if (sheet === 'history') setTimeout(function () { document.getElementById('history-open').click(); }, 200);
    if (sheet === 'provider') setTimeout(function () { document.getElementById('provider-open').click(); }, 200);
  });
</script>
</body>`,
  );

writeFileSync(out, html, "utf8");
console.log(`wrote ${out}`);
