package hybrid

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRemoteEmbedderOrderingAndAuth(t *testing.T) {
	var gotAuth string
	var gotBody embeddingsRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		// Return the two vectors OUT OF ORDER to exercise Index-based reassembly.
		_, _ = w.Write([]byte(`{"data":[{"index":1,"embedding":[0.7,0.8]},{"index":0,"embedding":[0.1,0.2]}]}`))
	}))
	defer srv.Close()

	e := &RemoteEmbedder{BaseURL: srv.URL + "/v1", APIKey: "secret", Model: "test-embed", Dim: 2}
	out, err := e.Embed([]string{"alpha", "beta"})
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	if gotAuth != "Bearer secret" {
		t.Errorf("auth header = %q", gotAuth)
	}
	if gotBody.Model != "test-embed" || len(gotBody.Input) != 2 || gotBody.Input[0] != "alpha" {
		t.Errorf("request body = %+v", gotBody)
	}
	// Reassembled in input order despite out-of-order response.
	if len(out) != 2 || out[0][0] != 0.1 || out[1][0] != 0.7 {
		t.Fatalf("wrong order: %v", out)
	}
}

func TestRemoteEmbedderErrors(t *testing.T) {
	t.Run("http error status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"bad model"}}`))
		}))
		defer srv.Close()
		if _, err := (&RemoteEmbedder{BaseURL: srv.URL + "/v1", Model: "x"}).Embed([]string{"t"}); err == nil {
			t.Fatal("expected error on non-200")
		}
	})
	t.Run("dim mismatch", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,2,3]}]}`))
		}))
		defer srv.Close()
		_, err := (&RemoteEmbedder{BaseURL: srv.URL + "/v1", Model: "x", Dim: 2}).Embed([]string{"t"})
		if err == nil || !strings.Contains(err.Error(), "dim") {
			t.Fatalf("expected dim mismatch error, got %v", err)
		}
	})
	t.Run("unconfigured base url", func(t *testing.T) {
		if _, err := (&RemoteEmbedder{}).Embed([]string{"t"}); err == nil {
			t.Fatal("expected error when BaseURL empty")
		}
	})
	t.Run("empty input", func(t *testing.T) {
		out, err := (&RemoteEmbedder{BaseURL: "http://x/v1"}).Embed(nil)
		if err != nil || out != nil {
			t.Fatalf("empty input: out=%v err=%v", out, err)
		}
	})
	t.Run("truncated response body", func(t *testing.T) {
		// The truncation is a transport-level error now and retried; shrink the
		// backoff so the three attempts don't stretch the test by 3s.
		old := embedRetryBackoff
		embedRetryBackoff = time.Millisecond
		defer func() { embedRetryBackoff = old }()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "1000")
			_, _ = w.Write([]byte(`{"data":[`))
		}))
		defer srv.Close()
		if _, err := (&RemoteEmbedder{BaseURL: srv.URL + "/v1", Model: "x"}).Embed([]string{"t"}); err == nil {
			t.Fatal("a body cut mid-transfer must surface as an error, not a partial decode")
		}
	})
}

func TestRemoteEmbedderImplementsEmbedder(t *testing.T) {
	var _ Embedder = (*RemoteEmbedder)(nil)
}

func TestRemoteEmbedderRetriesTransientFailures(t *testing.T) {
	old := embedRetryBackoff
	embedRetryBackoff = time.Millisecond
	defer func() { embedRetryBackoff = old }()

	t.Run("connection death then success", func(t *testing.T) {
		var attempts int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if atomic.AddInt32(&attempts, 1) <= 2 {
				// Kill the connection mid-handshake — the same shape as the
				// 2026-12-15 "read: connection reset by peer" gateway blip
				// that killed a 213-note rebuild with zero retries.
				panic(http.ErrAbortHandler)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,2]}]}`))
		}))
		defer srv.Close()
		out, err := (&RemoteEmbedder{BaseURL: srv.URL + "/v1", Model: "x", Dim: 2}).Embed([]string{"t"})
		if err != nil {
			t.Fatalf("embed after retries: %v", err)
		}
		if len(out) != 1 || len(out[0]) != 2 {
			t.Fatalf("out = %v", out)
		}
		if got := atomic.LoadInt32(&attempts); got != 3 {
			t.Fatalf("attempts = %d, want 3", got)
		}
	})

	t.Run("503 then success", func(t *testing.T) {
		var attempts int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if atomic.AddInt32(&attempts, 1) == 1 {
				http.Error(w, "overloaded", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1]}]}`))
		}))
		defer srv.Close()
		out, err := (&RemoteEmbedder{BaseURL: srv.URL + "/v1", Model: "x"}).Embed([]string{"t"})
		if err != nil {
			t.Fatalf("embed after 503 retry: %v", err)
		}
		if len(out[0]) != 1 {
			t.Fatalf("out = %v", out)
		}
		if got := atomic.LoadInt32(&attempts); got != 2 {
			t.Fatalf("attempts = %d, want 2", got)
		}
	})

	t.Run("4xx is the server's verdict and is not retried", func(t *testing.T) {
		var attempts int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&attempts, 1)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"bad model"}}`))
		}))
		defer srv.Close()
		if _, err := (&RemoteEmbedder{BaseURL: srv.URL + "/v1", Model: "x"}).Embed([]string{"t"}); err == nil {
			t.Fatal("expected error on 400")
		}
		if got := atomic.LoadInt32(&attempts); got != 1 {
			t.Fatalf("attempts = %d, want 1 (4xx must not retry)", got)
		}
	})

	t.Run("EmbedUnvalidated skips the width check Embed enforces", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,2,3,4,5]}]}`))
		}))
		defer srv.Close()
		e := &RemoteEmbedder{BaseURL: srv.URL + "/v1", Model: "x", Dim: 2}
		if _, err := e.Embed([]string{"t"}); err == nil {
			t.Fatal("Embed must reject a wrong-width vector")
		}
		out, err := e.EmbedUnvalidated([]string{"t"})
		if err != nil {
			t.Fatalf("EmbedUnvalidated: %v", err)
		}
		if len(out[0]) != 5 {
			t.Fatalf("out width = %d, want 5", len(out[0]))
		}
	})
}
