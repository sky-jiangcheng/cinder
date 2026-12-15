package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"repotory/internal/aiclient"
	"repotory/internal/aitools"
	"strings"
	"testing"
	"time"
)

// Function Calling loop (see aitools.go). The behaviours pinned here are the
// ones the protocol makes easy to get silently wrong:
//
//  1. The assistant echo of a tool-calling turn carries the tool_calls —
//     a tool message is only defined as the response to them, and strict
//     providers reject the pairing when the assistant half is missing.
//  2. A streamed tool_call reassembles from argument fragments and echoes
//     with the same id the UI was shown.
//  3. The round cap forces one final text-only round instead of returning
//     a tool-calling turn (which would surface as an empty reply).

// toolCallTurn is one provider answer that asks for list_projects.
func toolCallTurn(id string) map[string]any {
	return map[string]any{
		"choices": []map[string]any{{
			"message": map[string]any{
				"content": "",
				"tool_calls": []map[string]any{{
					"id":   id,
					"type": "function",
					"function": map[string]any{
						"name":      "list_projects",
						"arguments": "{}",
					},
				}},
			},
			"finish_reason": "tool_calls",
		}},
	}
}

// textTurn is one provider answer that speaks in words.
func textTurn(reply string) map[string]any {
	return map[string]any{
		"choices": []map[string]any{{
			"message":       map[string]any{"content": reply},
			"finish_reason": "stop",
		}},
	}
}

func respondJSON(t *testing.T, w http.ResponseWriter, body any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		t.Fatalf("encode stub response: %v", err)
	}
}

// messageAt walks the decoded request body's messages array.
func messageAt(t *testing.T, body map[string]any, i int) map[string]any {
	t.Helper()
	messages, ok := body["messages"].([]any)
	if !ok {
		t.Fatalf("request carried no messages array")
	}
	if i >= len(messages) {
		t.Fatalf("request had %d messages, wanted index %d", len(messages), i)
	}
	message, ok := messages[i].(map[string]any)
	if !ok {
		t.Fatalf("message %d is not an object", i)
	}
	return message
}

// isForcedRound reports whether a request is the round the loop forces to be
// text-only. The tool schemas stay in the request (a well-formed tool_choice
// needs them); the choice is pinned to "none".
func isForcedRound(body map[string]any) bool {
	choice, _ := body["tool_choice"].(string)
	return choice == "none"
}

func TestAskWithToolsEchoesToolCallsBackToTheProvider(t *testing.T) {
	requests := 0
	var followUp map[string]any
	handler := func(w http.ResponseWriter, r *http.Request) {
		requests++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if requests == 1 {
			respondJSON(t, w, toolCallTurn("call_1"))
			return
		}
		followUp = body
		respondJSON(t, w, textTurn("two projects"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	reply, _, err := aitools.Ask(context.Background(), cfg.provider(), []aiclient.Message{{Role: "user", Content: "how many projects?"}}, svc.toolRegistry.Definitions(), svc.toolRegistry, 5*time.Second)
	if err != nil {
		t.Fatalf("askWithTools: %v", err)
	}
	if reply != "two projects" {
		t.Fatalf("reply = %q, want the second turn's text", reply)
	}
	if requests != 2 {
		t.Fatalf("provider saw %d requests, want 2", requests)
	}

	// The echoed assistant turn must carry the tool_calls it emitted, and the
	// tool result must reference the same id — the pairing strict providers
	// validate.
	assistant := messageAt(t, followUp, 1)
	if assistant["role"] != "assistant" {
		t.Fatalf("message 1 role = %v, want assistant", assistant["role"])
	}
	calls, ok := assistant["tool_calls"].([]any)
	if !ok || len(calls) != 1 {
		t.Fatalf("assistant echo carries no tool_calls: %v", assistant["tool_calls"])
	}
	call, _ := calls[0].(map[string]any)
	if call["id"] != "call_1" {
		t.Fatalf("echoed tool_call id = %v, want call_1", call["id"])
	}
	tool := messageAt(t, followUp, 2)
	if tool["role"] != "tool" || tool["tool_call_id"] != "call_1" {
		t.Fatalf("tool message not paired with call_1: %v", tool)
	}
}

func TestStreamAskWithToolsReassemblesFragmentsAndEchoesThem(t *testing.T) {
	requests := 0
	var firstBody, followUp map[string]any
	var gotCalls [][2]string
	var gotResults []string
	var gotDeltas strings.Builder
	handler := func(w http.ResponseWriter, r *http.Request) {
		requests++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if requests == 1 {
			firstBody = body
		} else {
			followUp = body
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if requests == 1 {
			// The tool_call arrives as fragments across chunks: id and name in
			// the first, the arguments split over two more, the finish reason
			// on its own.
			_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{
					"tool_calls": []map[string]any{{
						"index": 0, "id": "call_9", "type": "function",
						"function": map[string]any{"name": "list_projects", "arguments": ""},
					}},
				}}},
			}) + "\n\n"))
			_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{
					"tool_calls": []map[string]any{{
						"index":    0,
						"function": map[string]any{"arguments": "{}"},
					}},
				}}},
			}) + "\n\n"))
			_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{}, "finish_reason": "tool_calls"}},
			}) + "\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{"content": "done"}}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{}, "finish_reason": "stop"}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	reply, _, err := aitools.AskStream(context.Background(),
		cfg.provider(),
		[]aiclient.Message{{Role: "user", Content: "how many projects?"}},
		svc.toolRegistry.Definitions(),
		svc.toolRegistry,
		func(delta string) { gotDeltas.WriteString(delta) },
		func(id, name string) { gotCalls = append(gotCalls, [2]string{id, name}) },
		func(id string, _ any) { gotResults = append(gotResults, id) },
		5*time.Second,
	)
	if err != nil {
		t.Fatalf("streamAskWithTools: %v", err)
	}
	if reply != "done" {
		t.Fatalf("reply = %q, want the second round's text", reply)
	}
	if len(gotCalls) != 1 || gotCalls[0] != [2]string{"call_9", "list_projects"} {
		t.Fatalf("onToolCall = %v, want one [call_9 list_projects]", gotCalls)
	}
	if len(gotResults) != 1 || gotResults[0] != "call_9" {
		t.Fatalf("onToolResult ids = %v, want [call_9]", gotResults)
	}
	if gotDeltas.String() != "done" {
		t.Fatalf("streamed deltas = %q, want only the final round's text", gotDeltas.String())
	}

	// The flag is what makes a provider answer in SSE. A plain Request used
	// here silently produced a JSON body that the SSE parser skipped, leaving
	// the UI on an empty reply with the dots spinning (2026-11-19).
	if firstBody["stream"] != true {
		t.Fatalf("first request has no stream:true: %v", firstBody["stream"])
	}
	if tools, ok := firstBody["tools"].([]any); !ok || len(tools) == 0 {
		t.Fatalf("first request carries no tools: %v", firstBody["tools"])
	}

	// The reassembled call echoes with the id the UI was shown.
	assistant := messageAt(t, followUp, 1)
	calls, ok := assistant["tool_calls"].([]any)
	if !ok || len(calls) != 1 {
		t.Fatalf("assistant echo carries no tool_calls: %v", assistant["tool_calls"])
	}
	call, _ := calls[0].(map[string]any)
	function, _ := call["function"].(map[string]any)
	if call["id"] != "call_9" || function["name"] != "list_projects" || function["arguments"] != "{}" {
		t.Fatalf("echoed call = %v, want call_9/list_projects/{}", call)
	}
	tool := messageAt(t, followUp, 2)
	if tool["role"] != "tool" || tool["tool_call_id"] != "call_9" {
		t.Fatalf("tool message not paired with call_9: %v", tool)
	}
}

func TestAskWithToolsRoundCapForcesAFinalTextOnlyRound(t *testing.T) {
	toolRequests := 0
	textRequests := 0
	handler := func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if isForcedRound(body) {
			textRequests++
			respondJSON(t, w, textTurn("final answer"))
			return
		}
		toolRequests++
		respondJSON(t, w, toolCallTurn("call_loop"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	reply, _, err := aitools.Ask(context.Background(), cfg.provider(), []aiclient.Message{{Role: "user", Content: "loop me"}}, svc.toolRegistry.Definitions(), svc.toolRegistry, 5*time.Second)
	if err != nil {
		t.Fatalf("askWithTools: %v", err)
	}
	if reply != "final answer" {
		t.Fatalf("reply = %q, want the forced text round's answer", reply)
	}
	if toolRequests != aitools.MaxRounds {
		t.Fatalf("%d tool rounds, want exactly aitools.MaxRounds (%d)", toolRequests, aitools.MaxRounds)
	}
	if textRequests != 1 {
		t.Fatalf("%d text-only rounds, want exactly 1", textRequests)
	}
}

// Omitting `tools` on the forced final round is not enough: the messages still
// carry the earlier tool-call turns, and a model can keep emitting tool_calls
// from that pattern — the failure the round cap exists to prevent. The forced
// final round therefore pins tool_choice to "none" as well, so the provider is
// explicitly told to answer in words.
func TestAskWithToolsPinsToolChoiceNoneOnTheForcedFinalRound(t *testing.T) {
	finalBody := map[string]any{}
	handler := func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if isForcedRound(body) {
			finalBody = body
			respondJSON(t, w, textTurn("final answer"))
			return
		}
		respondJSON(t, w, toolCallTurn("call_loop"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	reply, _, err := aitools.Ask(context.Background(), cfg.provider(),
		[]aiclient.Message{{Role: "user", Content: "loop me"}},
		svc.toolRegistry.Definitions(), svc.toolRegistry, 5*time.Second)
	if err != nil {
		t.Fatalf("askWithTools: %v", err)
	}
	if reply != "final answer" {
		t.Fatalf("reply = %q", reply)
	}
	if got := finalBody["tool_choice"]; got != "none" {
		t.Fatalf("forced final round tool_choice = %v, want %q", got, "none")
	}
	if _, hasTools := finalBody["tools"]; !hasTools {
		t.Fatalf("forced final round dropped the schemas tool_choice needs: %v", finalBody["tools"])
	}
}

// A strict endpoint can refuse tool_choice at the request-shape level. That is
// a complaint about the body, not an answer about the question, and the forced
// round is the only request that carries the field. Failing there would throw
// away five rounds of tool work over a shape the loop did not need: the round
// used to be sent with no tools at all, which such an endpoint accepts. So the
// loop retries it in that older shape, once.
func TestAskWithToolsRetriesTheForcedRoundWithoutToolChoiceWhenRejected(t *testing.T) {
	var retried map[string]any
	handler := func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if _, carriesChoice := body["tool_choice"]; carriesChoice {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"tool_choice is not supported by this model"}}`))
			return
		}
		if _, carriesTools := body["tools"]; !carriesTools {
			retried = body
			respondJSON(t, w, textTurn("answer without the field"))
			return
		}
		respondJSON(t, w, toolCallTurn("call_loop"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	reply, _, err := aitools.Ask(context.Background(), cfg.provider(),
		[]aiclient.Message{{Role: "user", Content: "loop me"}},
		svc.toolRegistry.Definitions(), svc.toolRegistry, 5*time.Second)
	if err != nil {
		t.Fatalf("askWithTools: %v", err)
	}
	if reply != "answer without the field" {
		t.Fatalf("reply = %q, want the answer from the retried round", reply)
	}
	if retried == nil {
		t.Fatal("the forced round was never retried without tool_choice")
	}
	if _, carriesChoice := retried["tool_choice"]; carriesChoice {
		t.Fatalf("the retried round still carries tool_choice: %v", retried)
	}
}

// The stream loop must make the same fallback as the batch loop: the two paths
// answering different subsets of endpoints is exactly the kind of asymmetry the
// "isomorphic loops" claim is supposed to rule out.
func TestStreamAskWithToolsRetriesTheForcedRoundWithoutToolChoiceWhenRejected(t *testing.T) {
	var retried map[string]any
	handler := func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if _, carriesChoice := body["tool_choice"]; carriesChoice {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"tool_choice is not supported by this model"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if _, carriesTools := body["tools"]; !carriesTools {
			retried = body
			_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{"content": "answer without the field"}}},
			}) + "\n\n"))
		} else {
			_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{
					"tool_calls": []map[string]any{{
						"index": 0, "id": "call_loop", "type": "function",
						"function": map[string]any{"name": "list_projects", "arguments": "{}"},
					}},
				}}},
			}) + "\n\n"))
		}
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{}, "finish_reason": "stop"}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	reply, _, err := aitools.AskStream(context.Background(), cfg.provider(),
		[]aiclient.Message{{Role: "user", Content: "loop me"}},
		svc.toolRegistry.Definitions(), svc.toolRegistry,
		func(string) {}, nil, nil, 5*time.Second)
	if err != nil {
		t.Fatalf("streamAskWithTools: %v", err)
	}
	if reply != "answer without the field" {
		t.Fatalf("reply = %q, want the answer from the retried round", reply)
	}
	if retried == nil {
		t.Fatal("the forced round was never retried without tool_choice")
	}
}

// The round cap forces one final text-only round, but a provider is free to
// answer it with a tool_call anyway. The call is uncallable now, yet the turn
// can still carry the answer in its content; the loop must return that text
// rather than fail the whole ask. Before this, the final round's native
// tool_call discarded a perfectly good answer and surfaced "the model kept
// requesting tools after the final round" for a question that had been answered.
func TestAskWithToolsSalvagesTextWhenModelStillCallsAfterFinalRound(t *testing.T) {
	toolRequests := 0
	finalRequests := 0
	handler := func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if isForcedRound(body) {
			finalRequests++
			respondJSON(t, w, map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": "The dominant patterns are observer and repository.",
						"tool_calls": []map[string]any{{
							"id":   "call_n",
							"type": "function",
							"function": map[string]any{
								"name":      "list_projects",
								"arguments": "{}",
							},
						}},
					},
					"finish_reason": "tool_calls",
				}},
			})
			return
		}
		toolRequests++
		respondJSON(t, w, toolCallTurn("call_loop"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	reply, reason, err := aitools.Ask(context.Background(), cfg.provider(),
		[]aiclient.Message{{Role: "user", Content: "what patterns?"}},
		svc.toolRegistry.Definitions(), svc.toolRegistry, 5*time.Second)
	if err != nil {
		t.Fatalf("askWithTools must salvage the text, got: %v", err)
	}
	if reply != "The dominant patterns are observer and repository." {
		t.Fatalf("reply = %q, want the salvaged text", reply)
	}
	// The salvaged turn is complete prose, so it must not carry the provider's
	// "tool_calls" through: the service maps that to "cut off by the output
	// limit" and offers a continue button on an answer that is already whole.
	if reason != "stop" {
		t.Fatalf("finish reason = %q, want %q for a salvaged turn", reason, "stop")
	}
	if toolRequests != aitools.MaxRounds {
		t.Fatalf("%d tool rounds, want %d", toolRequests, aitools.MaxRounds)
	}
	if finalRequests != 1 {
		t.Fatalf("%d text-only rounds, want 1", finalRequests)
	}
}

// The inline form (a tool call written as content) is uncallable once tools are
// gone, but the prose around it is still the answer: return it with the markup
// stripped instead of failing.
func TestAskWithToolsSalvagesInlineTextWhenModelStillCallsAfterFinalRound(t *testing.T) {
	toolRequests := 0
	finalRequests := 0
	handler := func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if isForcedRound(body) {
			finalRequests++
			respondJSON(t, w, map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": "The answer. " + "<tool" + "_call><function=list_projects></function></tool" + "_call>",
					},
					"finish_reason": "stop",
				}},
			})
			return
		}
		toolRequests++
		respondJSON(t, w, toolCallTurn("call_loop"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	reply, _, err := aitools.Ask(context.Background(), cfg.provider(),
		[]aiclient.Message{{Role: "user", Content: "what patterns?"}},
		svc.toolRegistry.Definitions(), svc.toolRegistry, 5*time.Second)
	if err != nil {
		t.Fatalf("askWithTools must salvage the inline text, got: %v", err)
	}
	if reply != "The answer." {
		t.Fatalf("reply = %q, want the prose with the markup stripped", reply)
	}
}

// A forced round that carries ONLY the inline call markup and no prose has no
// answer to salvage: stripping the markup leaves nothing. The loop used to
// error here — but the UI renders an error as an interrupted answer with a
// retry button, and a retry replays the identical conversation (the model's
// dialect ignores tool_choice, so the failure is systematic). It must return
// the readable fallback instead, and the forced round's request must carry
// the plain-language stop-calling instruction — the only lever that reaches
// an inline-dialect model.
func TestAskWithToolsErrorsWhenForcedRoundCarriesOnlyInlineMarkup(t *testing.T) {
	forcedBodies := make([]map[string]any, 0, 1)
	handler := func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if isForcedRound(body) {
			forcedBodies = append(forcedBodies, body)
			respondJSON(t, w, map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": "<tool" + "_call><function=list_projects></function></tool" + "_call>",
					},
					"finish_reason": "stop",
				}},
			})
			return
		}
		respondJSON(t, w, toolCallTurn("call_loop"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	reply, reason, err := aitools.Ask(context.Background(), cfg.provider(),
		[]aiclient.Message{{Role: "user", Content: "what patterns?"}},
		svc.toolRegistry.Definitions(), svc.toolRegistry, 5*time.Second)
	if err != nil {
		t.Fatalf("must degrade to the fallback text, got: %v", err)
	}
	if !strings.Contains(reply, "轮数上限") {
		t.Fatalf("reply = %q, want the fallback explanation", reply)
	}
	if reason != "stop" {
		t.Fatalf("reason = %q, want stop (an error reason shows a spurious truncation UI)", reason)
	}
	if len(forcedBodies) != 1 {
		t.Fatalf("forced rounds = %d, want 1", len(forcedBodies))
	}
	msgs, _ := forcedBodies[0]["messages"].([]any)
	last := msgs[len(msgs)-1].(map[string]any)
	if !strings.Contains(last["content"].(string), "不要再发起任何工具调用") {
		t.Fatalf("forced round messages end with %v, want the stop-calling instruction", last)
	}
}

// Streaming twin: the salvaged text has already been streamed, so the call must
// return it as the answer instead of erroring on the uncallable call.
func TestStreamAskWithToolsSalvagesTextWhenModelStillCallsAfterFinalRound(t *testing.T) {
	toolRequests := 0
	finalRequests := 0
	handler := func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if isForcedRound(body) {
			finalRequests++
			// The forced text-only round still answers with a tool call, but it
			// carries the answer as content too: the loop must return that text
			// rather than error on the uncallable call.
			_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{
					"content": "salvaged answer",
					"tool_calls": []map[string]any{{
						"index": 0, "id": "call_n", "type": "function",
						"function": map[string]any{"name": "list_projects", "arguments": "{}"},
					}},
				}}},
			}) + "\n\n"))
			_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{}, "finish_reason": "tool_calls"}},
			}) + "\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		toolRequests++
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{
				"tool_calls": []map[string]any{{
					"index": 0, "id": "call_loop", "type": "function",
					"function": map[string]any{"name": "list_projects", "arguments": "{}"},
				}},
			}}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{}, "finish_reason": "tool_calls"}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	var deltas strings.Builder
	reply, _, err := aitools.AskStream(context.Background(), cfg.provider(),
		[]aiclient.Message{{Role: "user", Content: "what patterns?"}},
		svc.toolRegistry.Definitions(), svc.toolRegistry,
		func(d string) { deltas.WriteString(d) }, nil, nil, 5*time.Second)
	if err != nil {
		t.Fatalf("streamAskWithTools must salvage the text, got: %v", err)
	}
	if reply != "salvaged answer" {
		t.Fatalf("reply = %q, want the salvaged text", reply)
	}
	if deltas.String() != "salvaged answer" {
		t.Fatalf("streamed deltas = %q, want the salvaged text", deltas.String())
	}
	if toolRequests != aitools.MaxRounds || finalRequests != 1 {
		t.Fatalf("tool rounds = %d, text-only rounds = %d; want %d and 1",
			toolRequests, finalRequests, aitools.MaxRounds)
	}
}

// Some models answer a tool-enabled request with the call written as CONTENT —
// `<tool_call><function=name><parameter=k>v</parameter></function></tool_call>`
// — instead of the tool_calls field. Observed live (nvidia/nemotron via
// OpenRouter, 2026-11-11): the model had picked the right repo and date, and
// the loop still never ran it; the raw XML reached the user as the answer.
func TestInlineToolCallsParse(t *testing.T) {
	raw := "Let me check. <tool_call>\n<function=query_daily_stats>\n<parameter=repo_path>\n/tmp/repo\n</parameter>\n<parameter=date>\n2026-11-10\n</parameter>\n</function>\n</tool_call>"
	calls := aitools.InlineToolCalls(raw)
	if len(calls) != 1 {
		t.Fatalf("parsed %d calls, want 1", len(calls))
	}
	if calls[0].Function.Name != "query_daily_stats" {
		t.Errorf("name = %q", calls[0].Function.Name)
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(calls[0].Function.Arguments), &args); err != nil {
		t.Fatalf("arguments not JSON: %v", err)
	}
	if args["repo_path"] != "/tmp/repo" || args["date"] != "2026-11-10" {
		t.Errorf("args = %v", args)
	}
	// The whitespace around parameter values must not survive into them.
	if strings.ContainsAny(calls[0].Function.Arguments, "\n") {
		t.Errorf("arguments keep raw newlines: %q", calls[0].Function.Arguments)
	}
	if calls := aitools.InlineToolCalls("just an answer with <tool_call> but no close"); len(calls) != 0 {
		t.Errorf("unclosed call parsed as %v", calls)
	}
	if calls := aitools.InlineToolCalls("plain answer"); len(calls) != 0 {
		t.Errorf("plain text parsed as %v", calls)
	}
}

// The DSML dialect: a DeepSeek-family gateway model (2026-12-15, live) answers
// a tool-enabled ask with its special-token markup in CONTENT —
// `<｜DSML｜ invoke name="tool">` blocks whose parameters carry a
// `string="true|false"` attribute marking text vs number. Full-width pipes are
// that family's token style. Same incident shape as the nemotron form above:
// right tool, right arguments, executed by nobody — raw markup as the answer.
func TestInlineToolCallsDSML(t *testing.T) {
	raw := "<｜DSML｜ calls> <｜DSML｜ invoke name=\"grep_code\"> <｜DSML｜ parameter name=\"file_glob\" string=\"true\">*.java</｜DSML｜ parameter> <｜DSML｜ parameter name=\"pattern\" string=\"true\">CaptchaService captchaService</｜DSML｜ parameter> <｜DSML｜ parameter name=\"repo_path\" string=\"true\">/tmp/CBiPay</｜DSML｜ parameter> </｜DSML｜ invoke> <｜DSML｜ invoke name=\"read_source_file\"> <｜DSML｜ parameter name=\"end_line\" string=\"false\">160</｜DSML｜ parameter> <｜DSML｜ parameter name=\"file_path\" string=\"true\">src/main/java/demo/Forget.java</｜DSML｜ parameter> <｜DSML｜ parameter name=\"start_line\" string=\"false\">100</｜DSML｜ parameter> </｜DSML｜ invoke> </｜DSML｜ calls>"
	calls := aitools.InlineToolCalls(raw)
	if len(calls) != 2 {
		t.Fatalf("parsed %d calls, want 2", len(calls))
	}
	if calls[0].Function.Name != "grep_code" || calls[1].Function.Name != "read_source_file" {
		t.Errorf("names = %q, %q", calls[0].Function.Name, calls[1].Function.Name)
	}
	var first map[string]any
	if err := json.Unmarshal([]byte(calls[0].Function.Arguments), &first); err != nil {
		t.Fatalf("arguments not JSON: %v", err)
	}
	if first["file_glob"] != "*.java" || first["repo_path"] != "/tmp/CBiPay" {
		t.Errorf("string args = %v", first)
	}
	var second map[string]any
	if err := json.Unmarshal([]byte(calls[1].Function.Arguments), &second); err != nil {
		t.Fatalf("arguments not JSON: %v", err)
	}
	// string="false" must arrive as a JSON number, or the tool handler's typed
	// unmarshal rejects it.
	if n, ok := second["start_line"].(float64); !ok || n != 100 {
		t.Errorf("start_line = %v (%T), want number 100", second["start_line"], second["start_line"])
	}
	if n, ok := second["end_line"].(float64); !ok || n != 160 {
		t.Errorf("end_line = %v (%T), want number 160", second["end_line"], second["end_line"])
	}
	if second["file_path"] != "src/main/java/demo/Forget.java" {
		t.Errorf("file_path = %v", second["file_path"])
	}
	// The ASCII-pipe variant is the same dialect with normalized tokens.
	ascii := "<|DSML| invoke name=\"grep_code\"> <|DSML| parameter name=\"pattern\" string=\"true\">sendSms</|DSML| parameter> </|DSML| invoke>"
	asciiCalls := aitools.InlineToolCalls(ascii)
	if len(asciiCalls) != 1 || asciiCalls[0].Function.Name != "grep_code" {
		t.Fatalf("ASCII variant parsed as %v", asciiCalls)
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(asciiCalls[0].Function.Arguments), &args); err != nil {
		t.Fatalf("arguments not JSON: %v", err)
	}
	if args["pattern"] != "sendSms" {
		t.Errorf("args = %v", args)
	}
	if calls := aitools.InlineToolCalls("<｜DSML｜ invoke name=\"grep_code\"> <｜DSML｜ parameter name=\"pattern\" string=\"true\">open</｜DSML｜ parameter>"); len(calls) != 0 {
		t.Errorf("unclosed DSML invoke parsed as %v", calls)
	}
	if calls := aitools.InlineToolCalls("plain answer, no markup"); len(calls) != 0 {
		t.Errorf("plain text parsed as %v", calls)
	}
}

// A mixed turn (prose around a DSML call) must not repeat the special-token
// syntax around the answer when the turn is salvaged as text.
func TestContentWithoutInlineCallsStripsDSML(t *testing.T) {
	mixed := "我先查一下。<｜DSML｜ invoke name=\"grep_code\"> <｜DSML｜ parameter name=\"pattern\" string=\"true\">captcha</｜DSML｜ parameter> </｜DSML｜ invoke></｜DSML｜ calls>查完了，结论如下。"
	got := aitools.ContentWithoutInlineCalls(mixed)
	if strings.Contains(got, "DSML") || strings.Contains(got, "grep_code") {
		t.Errorf("markup survived stripping: %q", got)
	}
	if !strings.Contains(got, "结论如下") {
		t.Errorf("prose lost: %q", got)
	}
}

// End to end through the non-streaming loop: the inline form must execute and
// feed the result back, exactly like a native tool_calls turn.
func TestAskWithToolsRunsInlineContentCalls(t *testing.T) {
	requests := 0
	var followUp map[string]any
	handler := func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 1 {
			respondJSON(t, w, map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": "<tool_call><function=list_projects></function></tool_call>",
					},
					"finish_reason": "stop",
				}},
			})
			return
		}
		followUp = map[string]any{}
		if err := json.NewDecoder(r.Body).Decode(&followUp); err != nil {
			t.Fatalf("decode follow-up: %v", err)
		}
		respondJSON(t, w, textTurn("two projects"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	reply, _, err := aitools.Ask(context.Background(), cfg.provider(), []aiclient.Message{{Role: "user", Content: "how many projects?"}}, svc.toolRegistry.Definitions(), svc.toolRegistry, 5*time.Second)
	if err != nil {
		t.Fatalf("askWithTools: %v", err)
	}
	if reply != "two projects" || requests != 2 {
		t.Fatalf("reply = %q after %d requests; the inline call did not loop", reply, requests)
	}
	// The tool result must reference the synthetic id the echo carried.
	tool := messageAt(t, followUp, 2)
	if tool["role"] != "tool" || tool["tool_call_id"] != "call_0" {
		t.Fatalf("tool message = %v, want tool_call_id call_0", tool)
	}
}

func stubChunk(t *testing.T, body any) string {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal stub chunk: %v", err)
	}
	return string(raw)
}

// TestAskWithToolsResolvesTheBaseURL is the regression for the "AI endpoint
// returned 404: Not Found" the assistant panel showed.
//
// The configured value is a BASE ("https://api.deepseek.com", ".../v1"), not a
// completions endpoint. Every other AI path resolved it through
// aiclient.CandidateURLs; the tool loop posted to the bare base, so a provider whose
// completions route sits one segment deeper answered 404 while Settings → AI
// still called the endpoint healthy.
func TestAskWithToolsResolvesTheBaseURL(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		// Only the real completions route answers; anything else is the 404 a
		// real provider returns for a bare base URL.
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"Not Found","code":404}}`))
			return
		}
		respondJSON(t, w, textTurn("resolved"))
	}
	// nil handler: the helper then leaves the base URL unset, so this test owns
	// it. The base is the ROOT — exactly what a user pastes from a provider's
	// docs page — while the completions route lives one segment deeper.
	svc := newAuditTestService(t, nil)
	srv := httptest.NewServer(http.HandlerFunc(handler))
	t.Cleanup(srv.Close)
	if err := svc.UpdateConfig("ai_chat_base_url", srv.URL); err != nil {
		t.Fatalf("set base url: %v", err)
	}

	reply, _, err := aitools.Ask(context.Background(), mustCfg(t, svc).provider(), []aiclient.Message{{Role: "user", Content: "hi"}}, nil, svc.toolRegistry, 5*time.Second)
	if err != nil {
		t.Fatalf("askWithTools must walk to the working URL, got: %v", err)
	}
	if reply != "resolved" {
		t.Fatalf("reply = %q", reply)
	}
}

// TestStreamAskWithToolsResolvesTheBaseURL is the streaming twin of
// TestAskWithToolsResolvesTheBaseURL, and it is the one that matters.
//
// The assistant panel STREAMS, so the streaming tool loop is the path the
// user actually hits. The batch loop learned to walk the candidate URLs; this
// one still posted to the bare base, which is why the panel kept saying
// "AI endpoint returned 404" while Settings → AI reported a healthy endpoint.
//
// The configured value is the ROOT of the endpoint — exactly what a user
// pastes from a provider's docs page — while the completions route lives one
// segment deeper.
func TestStreamAskWithToolsResolvesTheBaseURL(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"Not Found","code":404}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{"content": "resolved"}}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{}, "finish_reason": "stop"}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}
	// nil handler: the helper then leaves the base URL unset, so this test owns
	// it — the base is the ROOT, not the completions endpoint.
	svc := newAuditTestService(t, nil)
	srv := httptest.NewServer(http.HandlerFunc(handler))
	t.Cleanup(srv.Close)
	if err := svc.UpdateConfig("ai_chat_base_url", srv.URL); err != nil {
		t.Fatalf("set base url: %v", err)
	}

	var deltas strings.Builder
	reply, _, err := aitools.AskStream(context.Background(),
		mustCfg(t, svc).provider(),
		[]aiclient.Message{{Role: "user", Content: "hi"}},
		nil,
		svc.toolRegistry,
		func(d string) { deltas.WriteString(d) },
		nil,
		nil,
		5*time.Second,
	)
	if err != nil {
		t.Fatalf("streamAskWithTools must walk to the working URL, got: %v", err)
	}
	if reply != "resolved" {
		t.Fatalf("reply = %q", reply)
	}
	if deltas.String() != "resolved" {
		t.Fatalf("streamed deltas = %q, want the answer", deltas.String())
	}
}

// TestAskWithToolsDoesNotWalkCandidatesOnAuthFailure keeps the 404 rule narrow:
// a 401 is the endpoint answering, not a wrong URL, and retrying it against a
// guessed sibling path would turn one clear error into three confusing ones.
func TestAskWithToolsDoesNotWalkCandidatesOnAuthFailure(t *testing.T) {
	requests := 0
	handler := func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}
	svc := newAuditTestService(t, handler)

	_, _, err := aitools.Ask(context.Background(), mustCfg(t, svc).provider(), []aiclient.Message{{Role: "user", Content: "hi"}}, nil, svc.toolRegistry, 5*time.Second)
	if err == nil {
		t.Fatal("expected an auth error")
	}
	if !strings.Contains(err.Error(), "401") {
		t.Fatalf("error should name the status, got %v", err)
	}
	if requests != 1 {
		t.Fatalf("provider saw %d requests, want exactly 1 (no candidate walking on 401)", requests)
	}
}

// The streaming loop must not let inline markup reach the deltas: the panel
// appends every delta to the visible message and only replaces the text on a
// clean done event — a reader who stops mid-round, or an error mid-round,
// would otherwise keep raw call syntax on screen (observed 2026-12-15 as the
// answer itself). Parsing is covered by TestInlineToolCallsDSML; this pins the
// display contract end to end.
func TestStreamAskSuppressesInlineMarkupInDeltas(t *testing.T) {
	requests := 0
	handler := func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "text/event-stream")
		if requests == 1 {
			// The DSML shape from 2026-12-15, in two content chunks.
			for _, part := range []string{
				"<｜DSML｜ calls> <｜DSML｜ invoke name=\"list_projects\">",
				" </｜DSML｜ invoke> </｜DSML｜ calls>",
			} {
				_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
					"choices": []map[string]any{{"delta": map[string]any{"content": part}}},
				}) + "\n\n"))
			}
			_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{}, "finish_reason": "tool_calls"}},
			}) + "\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{"content": "two projects"}}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{}, "finish_reason": "stop"}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	var deltas strings.Builder
	toolsFired := 0
	reply, _, err := aitools.AskStream(context.Background(), cfg.provider(),
		[]aiclient.Message{{Role: "user", Content: "how many projects?"}},
		svc.toolRegistry.Definitions(), svc.toolRegistry,
		func(d string) { deltas.WriteString(d) }, func(id, name string) { toolsFired++ }, func(id string, r any) {},
		5*time.Second)
	if err != nil {
		t.Fatalf("AskStream: %v", err)
	}
	if reply != "two projects" {
		t.Fatalf("reply = %q", reply)
	}
	if toolsFired != 1 {
		t.Fatalf("tool calls fired = %d, want 1 (the inline call must run)", toolsFired)
	}
	if strings.Contains(deltas.String(), "DSML") || strings.Contains(deltas.String(), "invoke") {
		t.Fatalf("inline markup reached the deltas: %q", deltas.String())
	}
	if !strings.Contains(deltas.String(), "two projects") {
		t.Fatalf("final prose missing from deltas: %q", deltas.String())
	}
}

// Gateways sometimes normalize the special tokens inconsistently within one
// block: a full-width open closed by an ASCII close (or the reverse) must
// still parse, and one malformed invoke must not bury the well-formed invoke
// behind it — before this, a single missing close silently ended the scan and
// the whole round leaked as raw markup (2026-12-15, desktop ask).
func TestInlineToolCallsDSMLMixedDialectAndMalformed(t *testing.T) {
	mixed := "<｜DSML｜ invoke name=\"grep_code\"> <｜DSML｜ parameter name=\"pattern\" string=\"true\">sendSms</｜DSML｜ parameter> </|DSML| invoke>"
	calls := aitools.InlineToolCalls(mixed)
	if len(calls) != 1 || calls[0].Function.Name != "grep_code" {
		t.Fatalf("mixed-dialect block parsed as %v", calls)
	}

	reversed := "<|DSML| invoke name=\"list_projects\"> <｜DSML｜ parameter name=\"pattern\" string=\"true\">x</｜DSML｜ parameter> </｜DSML｜ invoke>"
	if calls := aitools.InlineToolCalls(reversed); len(calls) != 1 || calls[0].Function.Name != "list_projects" {
		t.Fatalf("reversed-dialect block parsed as %v", calls)
	}

	buried := "<｜DSML｜ invoke name=\"broken\"> <｜DSML｜ parameter name=\"p\" string=\"true\">v</｜DSML｜ parameter> <｜DSML｜ invoke name=\"list_projects\"> <｜DSML｜ parameter name=\"pattern\" string=\"true\">y</｜DSML｜ parameter> </｜DSML｜ invoke>"
	if calls := aitools.InlineToolCalls(buried); len(calls) != 1 || calls[0].Function.Name != "list_projects" {
		t.Fatalf("malformed invoke buried the good one: %v", calls)
	}
}

// A gateway connection that dies on connect must not cost the reader the ask:
// one silent retry for a round that produced zero bytes, then prose. Observed
// 2026-12-15 — openrouter resets killed the ask after round one and the panel
// kept the streamed preamble as if it were the answer.
func TestStreamAskRetriesTransportDeathBeforeFirstByte(t *testing.T) {
	requests := 0
	handler := func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "text/event-stream")
		if requests == 1 {
			_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{"content": "<｜DSML｜ invoke name=\"list_projects\"> </｜DSML｜ invoke>"}}},
			}) + "\n\n"))
			_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{}, "finish_reason": "tool_calls"}},
			}) + "\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		if requests == 2 {
			// Kill the connection before a single response byte: the transport
			// failure the retry guards. http.ErrAbortHandler keeps the server
			// quiet about it.
			panic(http.ErrAbortHandler)
		}
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{"content": "answered after retry"}}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{}, "finish_reason": "stop"}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	var deltas strings.Builder
	toolsFired := 0
	reply, _, err := aitools.AskStream(context.Background(), cfg.provider(),
		[]aiclient.Message{{Role: "user", Content: "q"}},
		svc.toolRegistry.Definitions(), svc.toolRegistry,
		func(d string) { deltas.WriteString(d) }, func(id, name string) { toolsFired++ }, func(id string, r any) {},
		5*time.Second)
	if err != nil {
		t.Fatalf("AskStream must survive one transport death: %v", err)
	}
	if requests != 3 {
		t.Fatalf("requests = %d, want 3 (call, dead retry, prose)", requests)
	}
	if reply != "answered after retry" || toolsFired != 1 {
		t.Fatalf("reply = %q, tools = %d", reply, toolsFired)
	}
	if strings.Contains(deltas.String(), "DSML") {
		t.Fatalf("markup reached deltas: %q", deltas.String())
	}
}

// Streaming twin of the empty-forced-round case: with no prose at all there
// is nothing to salvage, and the fallback must reach the UI as a DELTA (the
// reader's message body is built from what streamed) and come back as the
// reply — an error here would surface as "回答中断" with a retry button that
// replays the identical, systematically-failing conversation.
func TestStreamAskWithToolsFallsBackWhenForcedRoundIsCallsOnly(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if isForcedRound(body) {
			// Calls only, zero prose: nothing salvageable.
			_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{
					"content": "<tool" + "_call><function=list_projects></function></tool" + "_call>",
				}}},
			}) + "\n\n"))
			_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{}, "finish_reason": "stop"}},
			}) + "\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{
				"content": "<tool" + "_call><function=list_projects></function></tool" + "_call>",
			}}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{}, "finish_reason": "tool_calls"}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}
	svc := newAuditTestService(t, handler)
	cfg := mustCfg(t, svc)

	var deltas strings.Builder
	reply, reason, err := aitools.AskStream(context.Background(), cfg.provider(),
		[]aiclient.Message{{Role: "user", Content: "what patterns?"}},
		svc.toolRegistry.Definitions(), svc.toolRegistry,
		func(d string) { deltas.WriteString(d) }, nil, nil, 5*time.Second)
	if err != nil {
		t.Fatalf("stream must degrade to the fallback, got: %v", err)
	}
	if !strings.Contains(reply, "轮数上限") || reason != "stop" {
		t.Fatalf("reply = %q reason = %q, want the fallback and stop", reply, reason)
	}
	if deltas.String() != reply {
		t.Fatalf("streamed deltas = %q, want the fallback text streamed to the UI", deltas.String())
	}
}
