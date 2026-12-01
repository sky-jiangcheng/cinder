package service

import (
	"sort"
	"strconv"

	"repotory/internal/db"
)

// RecordAnswerFeedback stores a human vote on one answer and the evidence that
// answer cited. The vote itself never edits a note or page — it only feeds the
// ranking of future retrievals.
func (s *Service) RecordAnswerFeedback(question, answer string, vote int, refs []string) error {
	return db.InsertAnswerFeedback(s.db, question, answer, vote, refs)
}

// rankByEvidenceFeedback moves cited evidence up or down by its net human vote.
// Stable sorting keeps the original retriever order inside each score bucket,
// so a vote changes priority without changing which facts are eligible.
func rankByEvidenceFeedback(items []EvidenceItem, scores map[string]int) {
	if len(scores) == 0 {
		return
	}
	sort.SliceStable(items, func(i, j int) bool {
		return evidenceFeedbackScore(items[i], scores) > evidenceFeedbackScore(items[j], scores)
	})
}

func evidenceFeedbackScore(it EvidenceItem, scores map[string]int) int {
	// Handoff records lead the note channel by design (ADR-0040 decision 2);
	// a vote must not silently reorder that curated prefix.
	if it.Kind == "handoff" || (it.Type != "page" && it.Type != "note") {
		return 0
	}
	return scores[it.Type+":"+strconv.FormatInt(it.ID, 10)]
}
