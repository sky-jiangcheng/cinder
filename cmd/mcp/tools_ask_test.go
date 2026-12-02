package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"repotory/internal/bounds"
)

// repotory_ask is the question-answering tool (TODO Sprint 1.5).
//
// The one behaviour worth pinning without a live model is the fallback: an
// install with no AI endpoint must get keyword matches, and must be told they
// are keyword matches. Returning the old unqualified grep output under the
// name "ask" is how an agent ends up treating five note titles as a
// conclusion — the tool would be answering a question it never answered.

func TestAskWithoutAIEndpointLabelsItsFallback(t *testing.T) {
	ts := newTestServer(t)
	pid := ts.seedProject("demo", "/tmp/demo")
	if _, err := ts.svc.CreateNoteWithMeta(pid, "Retry policy", "the collector retries three times", "", "knowledge", "mcp"); err != nil {
		t.Fatal(err)
	}

	res := ts.call("repotory_ask", map[string]any{"query": "retry"})
	text := ts.text(res)
	if !strings.Contains(text, "NOT an answer") {
		t.Errorf("the fallback must say it is not an answer, got: %s", text)
	}
	if !strings.Contains(text, "Retry policy") {
		t.Errorf("the fallback must still carry the matches, got: %s", text)
	}
}

// With no match at all the tool says so, rather than answering with nothing
// that reads like an answer.
func TestAskWithoutAIEndpointReportsNoResults(t *testing.T) {
	ts := newTestServer(t)
	res := ts.call("repotory_ask", map[string]any{"query": "nothing-matches-this-token"})
	if got := ts.text(res); !strings.Contains(got, "No results found") {
		t.Errorf("message = %q, want it to report no results", got)
	}
}

// An empty query is still a usage error, not an empty answer.
func TestAskStillRequiresAQuery(t *testing.T) {
	ts := newTestServer(t)
	res := ts.call("repotory_ask", nil)
	if got := ts.text(res); !strings.Contains(got, "query is required") {
		t.Errorf("message = %q, want it to mention query is required", got)
	}
}

// An oversized path used to degrade silently to a cross-project answer
// (resolveProjectID returned 0). It must now be an explicit argument error —
// this assertion fails against the old behaviour.
func TestAskRejectsOversizedPath(t *testing.T) {
	ts := newTestServer(t)
	res := ts.call("repotory_ask", map[string]any{
		"query": "retry",
		"path":  strings.Repeat("p", bounds.MaxPathLen+1),
	})
	if !res.IsError {
		t.Fatalf("oversized path must be a tool error, got a cross-project answer: %s", ts.text(res))
	}
	if got := ts.text(res); !strings.Contains(got, "path too long") {
		t.Errorf("message = %q, want the length refusal", got)
	}
}

// The history argument is context, not the question: a malformed one must
// degrade to "no earlier turns", never to a call that fails without an answer.
func TestAskHistoryFromArgsAcceptsWhatClientsSend(t *testing.T) {
	cases := []struct {
		name string
		raw  any
		want int
	}{
		{"array of pairs", []any{
			map[string]any{"question": "why 503?", "answer": "it retries"},
			map[string]any{"question": "and staging?", "answer": "same"},
		}, 2},
		{"stringified array", `[{"question":"q","answer":"a"}]`, 1},
		{"one bad entry is dropped, not fatal", []any{
			map[string]any{"question": "kept", "answer": "a"},
			"not-an-object",
			map[string]any{"answer": "no question"},
		}, 2},
		{"nothing at all", nil, 0},
		{"not json", "{nope", 0},
		{"a number", 42.0, 0},
	}
	for _, tc := range cases {
		got := askHistoryFromArgs(tc.raw)
		if len(got) != tc.want {
			t.Errorf("%s: got %d turns, want %d (%+v)", tc.name, len(got), tc.want, got)
		}
	}
}

// The parser stays honest about keys: it reads `question`/`answer`, so a caller
// that sends some other shape gets no history rather than a half-filled one.
func TestAskHistoryFromArgsReadsTheDocumentedKeys(t *testing.T) {
	got := askHistoryFromArgs([]any{map[string]any{"query": "q", "reply": "a"}})
	if len(got) != 1 || got[0].Question != "" {
		t.Fatalf("got %+v, want one empty turn (the service drops it)", got)
	}
}

// The streamed answer's correlation token rides in params._meta, not in the
// tool's arguments: MCP reserves _meta for caller metadata, and mcp-go does not
// expose a tool handler's JSON-RPC id. This pins the wire shape → field mapping
// that lets a delta be addressed to the ask that started it when two overlap.
func TestAskRequestIDComesFromMeta(t *testing.T) {
	raw := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{` +
		`"name":"repotory_ask","arguments":{"query":"q"},` +
		`"_meta":{"requestId":"42"}}}`
	var req mcp.CallToolRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := askRequestID(req); got != "42" {
		t.Errorf("askRequestID = %q, want %q", got, "42")
	}
	// A request with no _meta must not fabricate a token: the client falls back
	// to its single in-flight ask, and a made-up id would route to nothing.
	if got := askRequestID(mcp.CallToolRequest{}); got != "" {
		t.Errorf("absent token = %q, want empty", got)
	}
}
