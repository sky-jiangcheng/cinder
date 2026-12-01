package db

import (
	"testing"
)

func TestAnswerFeedbackScores(t *testing.T) {
	database := setupTestDB(t)

	if err := InsertAnswerFeedback(database, "q", "a", 1, []string{"note:7", "page:3", "note:bad", "junk"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := InsertAnswerFeedback(database, "q", "a", -1, []string{"note:7"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := InsertAnswerFeedback(database, "q", "a", 1, []string{"page:3", "page:3"}); err != nil {
		t.Fatal(err)
	}

	scores := AnswerFeedbackScores(database)
	// 1 up + 5 down = -4, clamped to -3.
	if got := scores["note:7"]; got != -3 {
		t.Fatalf("note score = %d, want -3", got)
	}
	// 1 up from the batch + 2 more ups = +3.
	if got := scores["page:3"]; got != 3 {
		t.Fatalf("page score = %d, want 3", got)
	}
	if len(scores) != 2 {
		t.Fatalf("scores = %v, want exactly two targets", scores)
	}
}

func TestAnswerFeedbackWithoutRefs(t *testing.T) {
	database := setupTestDB(t)
	if err := InsertAnswerFeedback(database, "q", "a", 1, nil); err != nil {
		t.Fatal(err)
	}
	if err := InsertAnswerFeedback(database, "q", "a", 0, []string{"note:1"}); err == nil {
		t.Fatal("vote 0 must be rejected")
	}
	scores := AnswerFeedbackScores(database)
	if len(scores) != 0 {
		t.Fatalf("a vote with no citations must not change ranking: %v", scores)
	}
	var n int
	if err := database.QueryRow(`SELECT COUNT(*) FROM answer_feedback`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("feedback events = %d, err = %v", n, err)
	}
}
