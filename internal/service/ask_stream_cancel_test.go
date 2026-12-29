package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"repotory/internal/db"
)

// Stop must actually stop the model, not just the UI.
//
// The desktop's Stop button used to detach its event listener while the request
// ran to completion — the provider kept generating and the tokens were spent on
// an answer nobody would read. CancelAskStream closes the provider connection
// instead; this test holds the response open server-side and fails if the
// cancellation never reaches it.
func TestCancelAskStreamClosesTheProviderConnection(t *testing.T) {
	closed := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{"content": "半"}}},
		}) + "\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		// Hold the answer open until the client goes away, which is exactly
		// what cancelling the stream is supposed to cause.
		select {
		case <-r.Context().Done():
			closed <- struct{}{}
		case <-time.After(3 * time.Second):
			// Do not wedge httptest.Server.Close() when the cancel never
			// arrives; the assertion below reports that case.
		}
	}))
	defer srv.Close()

	svc, _ := setupService(t)
	if err := db.SetConfig(svc.db, "ai_chat_base_url", srv.URL); err != nil {
		t.Fatal(err)
	}
	if err := db.SetConfig(svc.db, "ai_chat_model", "test-model"); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var events []map[string]any
	res, err := svc.StartAskStream(context.Background(), 0, "q", nil, "", func(_ string, payload any) {
		m, ok := payload.(map[string]any)
		if !ok {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		events = append(events, m)
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if res.StreamID == "" {
		t.Fatal("the stream must come back with an id, or nothing can stop it")
	}

	// Wait for the first delta: cancelling earlier would race the goroutine
	// startup and could pass without ever reaching the provider.
	waitForStream(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(events) > 0
	}, "the stream never reached the provider")

	if err := svc.CancelAskStream(res.StreamID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling the stream did not close the provider connection")
	}

	// A stop is not a failure: the terminal event says "cancelled", never
	// "error", or the reader would be told their own decision went wrong.
	waitForStream(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, ev := range events {
			if v, ok := ev["cancelled"]; ok && v == true {
				return true
			}
			if msg, ok := ev["error"]; ok {
				t.Fatalf("a stop must not be reported as an error: %v", msg)
			}
		}
		return false
	}, "the stream did not settle as cancelled")

	// The stream is gone from the registry: stopping it twice is a caller
	// error, which is how the UI tells "already finished" from "just stopped".
	//
	// Wait for the entry to go rather than racing the goroutine's deferred
	// delete: the cancelled event is emitted before that function returns, so
	// the entry can still be there for a few instructions after the event is
	// observed. The polling reads the registry directly — calling
	// CancelAskStream to probe it would delete the entry and make the assertion
	// below pass for the wrong reason.
	waitForStream(t, func() bool {
		_, running := svc.askStreams.Load(res.StreamID)
		return !running
	}, "a settled stream stayed in the registry")
	if err := svc.CancelAskStream(res.StreamID); err == nil {
		t.Fatal("cancelling a settled stream must report that it is not running")
	}
}

// Cancelling something that was never running is a caller error, not a silent
// success — otherwise a UI cannot tell a stop that landed from one that missed.
func TestCancelAskStreamRejectsAnUnknownStream(t *testing.T) {
	svc, _ := setupService(t)
	if err := svc.CancelAskStream("ask-does-not-exist"); err == nil {
		t.Fatal("cancelling an unknown stream must return an error")
	}
	if err := svc.CancelAskStream("  "); err == nil {
		t.Fatal("an empty stream id must return an error")
	}
}

func waitForStream(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(msg)
}
