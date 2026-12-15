package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"repotory/internal/db"
)

// embeddingProbeServer fakes both halves of an OpenAI-compatible embedding
// provider: /embeddings returns 3-dim vectors, /models returns a mixed list
// (chat models, an embedding, a reranker) for the picker-filter tests.
func embeddingProbeServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/embeddings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{map[string]any{"index": 0, "embedding": []float32{1, 2, 3}}},
			})
		case r.URL.Path == "/v1/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{
					map[string]any{"id": "Qwen/Qwen3-8B"},
					map[string]any{"id": "BAAI/bge-m3"},
					map[string]any{"id": "BAAI/bge-reranker-v2-m3"},
					map[string]any{"id": "nvidia/nemotron-3-super"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
}

// The test button must report the width the endpoint ACTUALLY returned — that
// number is what every index rebuild will be sized to, and it is exactly what
// a model swap silently changes.
func TestProbeEmbeddingReportsDim(t *testing.T) {
	svc, _ := setupService(t)
	srv := embeddingProbeServer(t)
	defer srv.Close()

	res, err := svc.TestEmbedding(srv.URL+"/v1", "bge-m3", "key")
	if err != nil {
		t.Fatalf("TestEmbedding: %v", err)
	}
	if res.Dim != 3 {
		t.Fatalf("dim = %d, want 3", res.Dim)
	}
}

// The configured variant reads the stored endpoint + key server-side; the
// settings form only ever holds a masked key. Nothing configured → clean error.
func TestProbeEmbeddingConfigured(t *testing.T) {
	svc, _ := setupService(t)

	if _, err := svc.TestEmbeddingConfigured(); err == nil {
		t.Fatal("expected an error with nothing configured")
	}

	srv := embeddingProbeServer(t)
	defer srv.Close()
	for k, v := range map[string]string{
		"embedding_base_url": srv.URL + "/v1",
		"embedding_model":    "bge-m3",
		"embedding_api_key":  "stored-key",
	} {
		if err := db.SetConfig(svc.db, k, v); err != nil {
			t.Fatal(err)
		}
	}
	res, err := svc.TestEmbeddingConfigured()
	if err != nil {
		t.Fatalf("TestEmbeddingConfigured: %v", err)
	}
	if res.Dim != 3 {
		t.Fatalf("dim = %d, want 3", res.Dim)
	}
}

// The picker filters the endpoint's model list down to embedding-shaped ids —
// rerankers and chat models must not appear — but a filter matching nothing
// falls back to the FULL list, so unusual naming still leaves a choice.
func TestListEmbeddingModelsFilters(t *testing.T) {
	svc, _ := setupService(t)
	srv := embeddingProbeServer(t)
	defer srv.Close()

	res, err := svc.ListEmbeddingModels(srv.URL+"/v1", "key")
	if err != nil {
		t.Fatalf("ListEmbeddingModels: %v", err)
	}
	if len(res.Models) != 1 || res.Models[0] != "BAAI/bge-m3" {
		t.Fatalf("models = %v, want [BAAI/bge-m3] (reranker and chat excluded)", res.Models)
	}

	// Configured twin: same filter, stored endpoint.
	if err := db.SetConfig(svc.db, "embedding_base_url", srv.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	res, err = svc.ListEmbeddingModelsConfigured()
	if err != nil {
		t.Fatalf("ListEmbeddingModelsConfigured: %v", err)
	}
	if len(res.Models) != 1 || res.Models[0] != "BAAI/bge-m3" {
		t.Fatalf("configured models = %v, want [BAAI/bge-m3]", res.Models)
	}
}

// A provider with unusual naming must still leave the user something to pick:
// no embedding-shaped id at all → the full list comes back untouched.
func TestListEmbeddingModelsFallsBackWhenNothingMatches(t *testing.T) {
	svc, _ := setupService(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []any{map[string]any{"id": "some-unusual-chat-model"}},
		})
	}))
	defer srv.Close()
	res, err := svc.ListEmbeddingModels(srv.URL+"/v1", "")
	if err != nil {
		t.Fatalf("ListEmbeddingModels: %v", err)
	}
	if len(res.Models) != 1 || res.Models[0] != "some-unusual-chat-model" {
		t.Fatalf("models = %v, want the full list back", res.Models)
	}
}
