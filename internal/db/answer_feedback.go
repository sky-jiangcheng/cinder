package db

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

// Answer feedback is deliberately one row per cited evidence item, not a
// feedback row plus a join table: the ranking query only ever asks "what is
// the net vote for this page/note", and a flat row answers it with one GROUP BY.
const (
	answerFeedbackMaxRefs = 8
	answerFeedbackMaxChars = 400
)

// EnsureAnswerFeedback creates the feedback table and its target index. It is
// called from migration v34; keeping the DDL in one exported function means a
// database whose table was dropped can be repaired the same way as the wiki
// layer (EnsureWikiSchema).
func EnsureAnswerFeedback(database *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS answer_feedback (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			question TEXT NOT NULL DEFAULT '',
			answer_excerpt TEXT NOT NULL DEFAULT '',
			vote INTEGER NOT NULL CHECK (vote IN (-1, 1)),
			evidence_type TEXT NOT NULL DEFAULT '',
			evidence_id INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS answer_feedback_target_idx
			ON answer_feedback(evidence_type, evidence_id)`,
	}
	for _, stmt := range stmts {
		if _, err := database.Exec(stmt); err != nil {
			return fmt.Errorf("ensure answer feedback: %w", err)
		}
	}
	return nil
}

func clipAnswerFeedback(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > answerFeedbackMaxChars {
		r = r[:answerFeedbackMaxChars]
	}
	return string(r)
}

// InsertAnswerFeedback stores one vote. refs use the same "page:12" / "note:7"
// shape the answer renders as citations; unknown or malformed refs are skipped
// rather than failing the whole vote. A vote with no usable refs is still
// stored (type='', id=0) so the feedback event is not lost.
func InsertAnswerFeedback(database *sql.DB, question, answerExcerpt string, vote int, refs []string) error {
	if vote != 1 && vote != -1 {
		return fmt.Errorf("answer feedback vote must be 1 or -1, got %d", vote)
	}
	if len(refs) > answerFeedbackMaxRefs {
		return fmt.Errorf("too many evidence refs: %d", len(refs))
	}
	tx, err := database.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	insert := func(evidenceType string, evidenceID int64) error {
		_, err := tx.Exec(
			`INSERT INTO answer_feedback(question, answer_excerpt, vote, evidence_type, evidence_id)
			 VALUES (?, ?, ?, ?, ?)`,
			clipAnswerFeedback(question), clipAnswerFeedback(answerExcerpt), vote, evidenceType, evidenceID,
		)
		return err
	}

	stored := 0
	for _, ref := range refs {
		typ, rawID, ok := strings.Cut(ref, ":")
		if !ok || (typ != "page" && typ != "note") {
			continue
		}
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		if err := insert(typ, id); err != nil {
			return err
		}
		stored++
	}
	if stored == 0 {
		if err := insert("", 0); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AnswerFeedbackScores returns the net vote per evidence target, clamped to
// [-3, 3]. Clamping matters: one loud vote should not pin a citation at the top
// of every future answer forever, but a consistent direction should still win.
func AnswerFeedbackScores(database *sql.DB) map[string]int {
	scores := map[string]int{}
	rows, err := database.Query(
		`SELECT evidence_type, evidence_id, SUM(vote) FROM answer_feedback
		 WHERE evidence_type <> '' GROUP BY evidence_type, evidence_id`,
	)
	if err != nil {
		return scores // feedback is an enhancement, never a reason to fail retrieval
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var typ string
		var id, net int
		if rows.Scan(&typ, &id, &net) != nil {
			continue
		}
		if net > 3 {
			net = 3
		} else if net < -3 {
			net = -3
		}
		scores[typ+":"+strconv.Itoa(id)] = net
	}
	return scores
}
