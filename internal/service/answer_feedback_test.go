package service

import (
	"strconv"
	"testing"
)

func TestRankByEvidenceFeedback(t *testing.T) {
	items := []EvidenceItem{
		{Type: "page", ID: 1},
		{Type: "note", ID: 2},
		{Type: "note", ID: 3, Kind: "handoff"},
		{Type: "page", ID: 4},
	}
	scores := map[string]int{"page:1": -2, "note:2": 2, "note:3": -3}

	rankByEvidenceFeedback(items, scores)

	// Positive rises, negative falls, handoff keeps its curated position among
	// the zero-bucket items and the zero-bucket keeps its original order.
	want := []string{"note:2", "note:3", "page:4", "page:1"}
	for i, w := range want {
		got := items[i].Type + ":" + strconv.FormatInt(items[i].ID, 10)
		if got != w {
			t.Fatalf("position %d = %s, want %s", i, got, w)
		}
	}
}

func TestRankByEvidenceFeedbackNoVotesIsNoOp(t *testing.T) {
	items := []EvidenceItem{{Type: "page", ID: 3}, {Type: "note", ID: 1}, {Type: "page", ID: 2}}
	rankByEvidenceFeedback(items, nil)
	for i, want := range []int64{3, 1, 2} {
		if items[i].ID != want {
			t.Fatalf("position %d = %d, want %d", i, items[i].ID, want)
		}
	}
}
