package service

import (
	"strings"
	"testing"
)

// The grounding gate (ai_grounding.go) only annotates, never blocks. These
// tests pin the decision boundaries so a later refactor cannot quietly start
// annotating grounded answers or stop annotating ungrounded ones.

func TestAssertsFactsFlagsNumbersAndRosters(t *testing.T) {
	// A bare digit is a fact assertion.
	if !assertsFacts("昨日共 35 次提交") {
		t.Errorf("digit should assert facts: %q", "昨日共 35 次提交")
	}
	// A multi-item roster is a fact assertion even without digits here.
	roster := "- pay-base\n- pay-gateway\n- pay-channel"
	if !assertsFacts(roster) {
		t.Errorf("roster should assert facts:\n%s", roster)
	}
	// An honest "no data" answer asserts nothing - it must NOT be annotated.
	if assertsFacts("未扫描过该仓库，无数据") {
		t.Errorf("honest no-data reply must not count as asserting facts")
	}
	if assertsFacts("我不确定，需要查询确认。") {
		t.Errorf("hedge-only reply must not count as asserting facts")
	}
}

func TestLooksLikeStatsQuestionCoversRostersButNotConventions(t *testing.T) {
	// (a) the contributor / roster family must now prefetch - these are
	// measurement-shaped and must not be answered from memory.
	for _, q := range []string{
		"这个仓库有哪些贡献者",
		"谁提交了 pay-base",
		"我有哪些仓库",
		"list the contributors",
		"which projects have commits",
	} {
		if !looksLikeStatsQuestion(q) {
			t.Errorf("roster question should be stats-shaped: %q", q)
		}
	}
	// A question ABOUT commit conventions is still not a stats question.
	if looksLikeStatsQuestion("commit message 规范是什么") {
		t.Errorf("convention question must stay non-stats")
	}
	if looksLikeStatsQuestion("如何写好的提交信息") {
		t.Errorf("how-to question must stay non-stats")
	}
}

// mkRec builds a recordingCaller with a pre-populated success map. Call() is
// never invoked, so a nil inner registry is safe here: only ok is read.
func mkRec(ok map[string]bool) *recordingCaller {
	r := newRecordingCaller(nil)
	for k, v := range ok {
		r.ok[k] = v
	}
	return r
}

func TestGroundingTailStaysSilentWhenGrounded(t *testing.T) {
	svc, _ := setupService(t)
	question := "昨日代码提交量"

	// A live prefetch block already grounded the numbers.
	if got := svc.groundingTail(question, "35 commits", "Live measurements…", mkRec(nil)); got != "" {
		t.Errorf("prefetch-grounded answer must stay silent, got: %s", got)
	}
	// A successful measurement tool grounded the answer.
	rec := mkRec(map[string]bool{"query_daily_stats": true})
	if got := svc.groundingTail(question, "35 commits", "", rec); got != "" {
		t.Errorf("measurement-tool-grounded answer must stay silent, got: %s", got)
	}
	// A non-measurement tool (roster browsing) does NOT ground a volume question.
	browseOnly := mkRec(map[string]bool{"list_projects": true})
	if got := svc.groundingTail(question, "35 commits", "", browseOnly); got == "" {
		t.Errorf("volume answer with only a browsing tool should be annotated")
	}
}

func TestGroundingTailAnnotatesAnUngroundedMeasurement(t *testing.T) {
	svc, _ := setupService(t)

	// Stats question, no prefetch block, no measurement tool, answer asserts a
	// number: this is exactly the unverified claim the gate exists to mark.
	got := svc.groundingTail("昨日代码提交量", "昨日共 35 次提交", "", mkRec(nil))
	if !strings.Contains(got, "UNVERIFIED") {
		t.Errorf("ungrounded measurement answer must be annotated, got: %q", got)
	}

	// The same shape but a plain (non-measurement) question: the gate must stay
	// silent - it only guards measurement-shaped answers.
	if got := svc.groundingTail("这个项目的架构是怎样的", "采用分层设计", "", mkRec(nil)); got != "" {
		t.Errorf("non-measurement question must not be annotated, got: %s", got)
	}
}

// A Chinese answer usually spells its numbers out. The gate exists for answers
// written in Chinese, so "三十五次" has to count as asserting a number exactly
// as "35 次" does - otherwise the most common phrasing in this product slips
// through unannotated.
func TestGroundingTailSeesChineseNumerals(t *testing.T) {
	svc, _ := setupService(t)
	question := "昨日代码提交量"

	for _, reply := range []string{
		"昨日提交了三十五次",
		"共写了两百行",
		"昨天有两次提交，今天一次也没有",
		"大约三千行代码",
		"昨日的提交数是３５", // full-width digits from a CJK input method
	} {
		if got := svc.groundingTail(question, reply, "", mkRec(nil)); !strings.Contains(got, "UNVERIFIED") {
			t.Errorf("reply asserting a Chinese numeral must be annotated: %q", reply)
		}
	}

	// Numerals that are ordinary prose rather than counts must NOT be read as
	// assertions: 两 and 半 are deliberately outside the pattern.
	for _, reply := range []string{
		"我不确定，需要查询确认。",
		"未扫描过该仓库，无数据",
	} {
		if got := svc.groundingTail(question, reply, "", mkRec(nil)); got != "" {
			t.Errorf("honest no-data reply must stay unannotated: %q -> %s", reply, got)
		}
	}
}
