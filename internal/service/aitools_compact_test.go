package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"repotory/internal/aiclient"
	"repotory/internal/aitools"
)

// TestToolResultCompressedInLoop pins the wiring, not just the helper: an
// oversized tool result must reach the model compressed (head+tail marker),
// and the tool message carried over to the next round must stay bounded.
func TestToolResultCompressedInLoop(t *testing.T) {
	requests := 0
	var secondBody map[string]any
	handler := func(w http.ResponseWriter, r *http.Request) {
		requests++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if requests == 1 {
			respondJSON(t, w, map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": "",
						"tool_calls": []map[string]any{{
							"id": "c1", "type": "function",
							"function": map[string]any{"name": "big_tool", "arguments": "{}"},
						}},
					},
					"finish_reason": "tool_calls",
				}},
			})
			return
		}
		secondBody = body
		respondJSON(t, w, textTurn("ok"))
	}
	svc := newAuditTestService(t, handler)
	svc.toolRegistry.Register("big_tool", "returns a large payload", map[string]any{"type": "object"},
		func(_ context.Context, _ map[string]any) (any, error) {
			return map[string]any{"content": strings.Repeat("x", 64<<10)}, nil
		})
	cfg := mustCfg(t, svc)
	if _, _, err := aitools.Ask(context.Background(), cfg.provider(), []aiclient.Message{{Role: "user", Content: "hi"}},
		svc.toolRegistry.Definitions(), svc.toolRegistry, 5*time.Second); err != nil {
		t.Fatalf("ask: %v", err)
	}
	msg := messageAt(t, secondBody, 2)
	content, _ := msg["content"].(string)
	if !strings.Contains(content, "tool result compressed") {
		t.Fatalf("tool result was not compressed: %d bytes", len(content))
	}
	if len(content) > aitools.MaxToolResultBytes+1024 {
		t.Fatalf("compressed tool result still %d bytes", len(content))
	}
}
