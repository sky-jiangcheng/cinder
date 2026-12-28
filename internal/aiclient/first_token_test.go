package aiclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A connected endpoint that never emits a delta must fail within the
// first-token budget instead of holding the ask until the 5-minute ceiling.
func TestPostJSONToolStreamWithFirstToken_HungEndpointFailsFast(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		// Connected, headers sent, but no SSE data ever arrives.
		<-r.Context().Done()
	}))
	defer srv.Close()

	var deltas int
	start := time.Now()
	_, _, err := PostJSONToolStreamWithFirstToken(
		context.Background(), srv.URL, "", []byte(`{}`),
		func(string) { deltas++ }, nil, 80*time.Millisecond,
	)
	if !errors.Is(err, ErrFirstTokenTimeout) {
		t.Fatalf("err = %v, want ErrFirstTokenTimeout", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("took %s, expected fail-fast within ~80ms", elapsed)
	}
	if hits != 1 {
		t.Fatalf("endpoint hit %d times, want 1 (first-token timeout is a verdict, not a retry)", hits)
	}
	if deltas != 0 {
		t.Fatalf("got %d deltas, want 0", deltas)
	}
}

// A stream that emits its first delta before the budget must not be cancelled
// even if the rest of the answer takes longer than the budget.
func TestPostJSONToolStreamWithFirstToken_SlowBodyAfterFirstDeltaSurvives(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(150 * time.Millisecond)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\" world\"},\"finish_reason\":\"stop\"}]}\n\n")
	}))
	defer srv.Close()

	var got string
	_, _, err := PostJSONToolStreamWithFirstToken(
		context.Background(), srv.URL, "", []byte(`{}`),
		func(s string) { got += s }, nil, 60*time.Millisecond,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "hello world" {
		t.Fatalf("got %q, want %q", got, "hello world")
	}
}

func TestFirstTokenTimeoutEnv(t *testing.T) {
	t.Setenv("REPOTORY_AI_FIRST_TOKEN_TIMEOUT", "")
	if got := FirstTokenTimeout(); got != 60*time.Second {
		t.Fatalf("default = %s, want 60s", got)
	}
	t.Setenv("REPOTORY_AI_FIRST_TOKEN_TIMEOUT", "0")
	if got := FirstTokenTimeout(); got != 0 {
		t.Fatalf("disabled = %s, want 0", got)
	}
	t.Setenv("REPOTORY_AI_FIRST_TOKEN_TIMEOUT", "25")
	if got := FirstTokenTimeout(); got != 25*time.Second {
		t.Fatalf("custom = %s, want 25s", got)
	}
	t.Setenv("REPOTORY_AI_FIRST_TOKEN_TIMEOUT", "nonsense")
	if got := FirstTokenTimeout(); got != 60*time.Second {
		t.Fatalf("invalid = %s, want 60s", got)
	}
	if !strings.Contains(ErrFirstTokenTimeout.Error(), "no response") {
		t.Fatalf("unexpected sentinel message: %s", ErrFirstTokenTimeout)
	}
}
