package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"repotory/internal/db"
)

// A follow-up only works if the earlier exchange actually reaches the model.
// These tests pin the three things that can silently break it: the turns are in
// the request, what does NOT survive a resend is stripped, and the cap keeps the
// NEWEST turns rather than the oldest.

func TestNormalizeHistoryDropsUnansweredTurns(t *testing.T) {
	got := normalizeHistory([]AskTurn{
		{Question: "why 503?", Answer: "the collector retries"},
		{Question: "and staging?", Answer: "   "}, // asked, never answered
		{Question: "", Answer: "an orphan reply"},
	})
	if len(got) != 1 {
		t.Fatalf("kept %d turns, want 1 (an exchange needs both halves)", len(got))
	}
	if got[0].Question != "why 503?" {
		t.Errorf("kept the wrong turn: %q", got[0].Question)
	}
}

func TestNormalizeHistoryKeepsTheNewestTurns(t *testing.T) {
	var history []AskTurn
	for i := 0; i < askHistoryMaxTurns+4; i++ {
		history = append(history, AskTurn{
			Question: "q" + string(rune('A'+i)),
			Answer:   "a" + string(rune('A'+i)),
		})
	}
	got := normalizeHistory(history)
	if len(got) != askHistoryMaxTurns {
		t.Fatalf("kept %d turns, want the cap of %d", len(got), askHistoryMaxTurns)
	}
	wantFirst := "q" + string(rune('A'+4))
	if got[0].Question != wantFirst {
		t.Errorf("oldest kept = %q, want %q (the OLDEST are the ones to drop)", got[0].Question, wantFirst)
	}
	if got[len(got)-1].Question != "q"+string(rune('A'+askHistoryMaxTurns+3)) {
		t.Errorf("newest kept = %q", got[len(got)-1].Question)
	}
}

// An earlier answer arrives with refs ([P1]) that point into a source list this
// request does not resend. Leaving them in produces a citation that resolves to
// whatever this turn's first source happens to be — a citation to the wrong page.
func TestNormalizeHistoryStripsCitationsAndSourceLists(t *testing.T) {
	got := normalizeHistory([]AskTurn{{
		Question: "why 503?",
		Answer: "The collector retries [P1] three times [N2], see arr[0] for the table." +
			"\n\nSources:\n[P1] page \"Retry policy\" (id 42)\n[N2] note \"Collector\" (id 7)\n",
	}})
	answer := got[0].Answer
	for _, ref := range []string{"[P1]", "[N2]", "Sources:"} {
		if strings.Contains(answer, ref) {
			t.Errorf("answer still carries %q: %q", ref, answer)
		}
	}
	if !strings.Contains(answer, "arr[0]") {
		t.Errorf("array indexing was mistaken for a citation: %q", answer)
	}
	if !strings.Contains(answer, "retries three times") {
		t.Errorf("stripping damaged the prose: %q", answer)
	}
}

func TestNormalizeHistoryClipsLongText(t *testing.T) {
	got := normalizeHistory([]AskTurn{{
		Question: strings.Repeat("问", askHistoryQuestionRunes+50),
		Answer:   strings.Repeat("答", askHistoryAnswerRunes+50),
	}})
	if n := len([]rune(got[0].Question)); n > askHistoryQuestionRunes+2 {
		t.Errorf("question kept %d runes, want ~%d", n, askHistoryQuestionRunes)
	}
	if n := len([]rune(got[0].Answer)); n > askHistoryAnswerRunes+2 {
		t.Errorf("answer kept %d runes, want ~%d", n, askHistoryAnswerRunes)
	}
}

// The messages the model receives, in order: system, the earlier turns oldest
// first, the question. The header that explains the earlier turns appears only
// when there are some.
func TestEvidenceMessagesPlaceHistoryBeforeTheQuestion(t *testing.T) {
	svc, _ := setupService(t)
	history := []AskTurn{
		{Question: "why 503?", Answer: "the collector retries"},
		{Question: "and staging?", Answer: "same policy"},
	}
	msgs := svc.evidenceMessages(context.Background(), 0, "so what should I change?", "EVIDENCE", history)
	if len(msgs) != 6 {
		t.Fatalf("got %d messages, want 6 (system + 2 pairs + question): %+v", len(msgs), msgs)
	}
	if msgs[0].Role != "system" || !strings.Contains(msgs[0].Content, "continues a conversation") {
		t.Errorf("first message must be the system prompt carrying the continuation note: %q", msgs[0].Content)
	}
	wantRoles := []string{"user", "assistant", "user", "assistant", "user"}
	for i, want := range wantRoles {
		if got := msgs[i+1].Role; got != want {
			t.Errorf("message %d role = %q, want %q", i+1, got, want)
		}
	}
	if msgs[5].Content != "so what should I change?" {
		t.Errorf("the question must be last, got %q", msgs[5].Content)
	}

	plain := svc.evidenceMessages(context.Background(), 0, "why 503?", "EVIDENCE", nil)
	if len(plain) != 2 {
		t.Fatalf("a first question must stay system+question, got %d messages", len(plain))
	}
	if strings.Contains(plain[0].Content, "continues a conversation") {
		t.Error("the continuation note must not appear on a first question")
	}
}

// End to end over HTTP: the earlier turn is in the request body the provider
// actually receives, as a real user/assistant pair.
func TestAskAIWithEvidenceSendsTheEarlierTurns(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(mustJSON("stop", "继续")))
	}))
	defer srv.Close()

	svc, _ := setupService(t)
	if err := db.SetConfig(svc.db, "ai_chat_base_url", srv.URL); err != nil {
		t.Fatal(err)
	}
	if err := db.SetConfig(svc.db, "ai_chat_model", "test-model"); err != nil {
		t.Fatal(err)
	}

	_, err := svc.AskAIWithEvidence(context.Background(), 0, "那 staging 呢？", EvidenceBudget{MaxItems: 1}, []AskTurn{
		{Question: "为什么 503 要重试？", Answer: "因为采集器对上游限流做了退避 [P1]。"},
	}, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("request body is not a chat request: %v", err)
	}
	var seen []string
	for _, m := range req.Messages {
		seen = append(seen, m.Role+":"+m.Content)
	}
	joined := strings.Join(seen, "\n")
	if !strings.Contains(joined, "user:为什么 503 要重试？") {
		t.Errorf("the earlier question is missing from the request:\n%s", joined)
	}
	if !strings.Contains(joined, "assistant:因为采集器对上游限流做了退避") {
		t.Errorf("the earlier answer is missing from the request:\n%s", joined)
	}
	if strings.Contains(joined, "[P1]") {
		t.Errorf("a stale citation reached the model:\n%s", joined)
	}
	if last := req.Messages[len(req.Messages)-1]; last.Content != "那 staging 呢？" {
		t.Errorf("the new question must be the last message, got %q", last.Content)
	}
}

// The stream is a transport, not a different conversation: the same earlier
// turns must reach the provider on the streaming path, otherwise "the answer is
// the same, only sooner" stops being true the moment a user follows up.
func TestAskAIWithEvidenceStreamSendsTheEarlierTurns(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{"content": "继续"}}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: " + stubChunk(t, map[string]any{
			"choices": []map[string]any{{"delta": map[string]any{}, "finish_reason": "stop"}},
		}) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()

	svc, _ := setupService(t)
	if err := db.SetConfig(svc.db, "ai_chat_base_url", srv.URL); err != nil {
		t.Fatal(err)
	}
	if err := db.SetConfig(svc.db, "ai_chat_model", "test-model"); err != nil {
		t.Fatal(err)
	}

	var streamed strings.Builder
	_, err := svc.AskAIWithEvidenceStream(context.Background(), 0, "那 staging 呢？", EvidenceBudget{MaxItems: 1},
		[]AskTurn{{Question: "为什么 503 要重试？", Answer: "因为采集器对上游限流做了退避 [P1]。"}},
		"",
		func(delta string) { streamed.WriteString(delta) },
		func(_, _, _ string) {},
		func(_, _ string) {},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if streamed.String() != "继续" {
		t.Errorf("deltas = %q, want %q", streamed.String(), "继续")
	}

	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("request body is not a chat request: %v", err)
	}
	var seen []string
	for _, m := range req.Messages {
		seen = append(seen, m.Role+":"+m.Content)
	}
	joined := strings.Join(seen, "\n")
	if !strings.Contains(joined, "user:为什么 503 要重试？") {
		t.Errorf("the earlier question is missing from the streamed request:\n%s", joined)
	}
	if !strings.Contains(joined, "assistant:因为采集器对上游限流做了退避") {
		t.Errorf("the earlier answer is missing from the streamed request:\n%s", joined)
	}
	if strings.Contains(joined, "[P1]") {
		t.Errorf("a stale citation reached the model:\n%s", joined)
	}
}
