package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The code pre-fetch exists because the configured model may never call
// grep_code (observed 2026-12-22: a freshly pushed symbol was answered with a
// "another branch's working copy" guess instead of a grep). The block is what
// the model actually reads, so these tests pin its detection and rendering.

func TestLooksLikeCodeQuestion(t *testing.T) {
	cases := []struct {
		question string
		want     bool
	}{
		// intent marker + symbol-like token.
		{"FaceIdController 里获取人脸核验 token 的逻辑在哪", true},
		{"createCbVirtualCustomer 里生成翻译件的逻辑为什么被删掉了", true},
		{"getToken 这个函数在哪里定义的", true},
		{"看下 safe_cst_face_id 相关的实现", true},
		{"Where is getToken implemented?", true},
		{"find the FaceIdController class", true},
		// quoted symbol is the strongest signal.
		{"`FaceIdController.java` 里调用了谁", true},
		// Meta-questions ABOUT code are not read-this-symbol asks.
		{"代码规范怎么写比较好", false},
		{"编码风格有什么建议", false},
		{"code style best practice", false},
		// Stats questions must not double-fire as code questions.
		{"昨日代码提交量", false},
		// No symbol token — a marker alone is not enough.
		{"这段代码是什么意思", false},
		{"这个函数怎么实现", false},
		// Ordinary chat.
		{"你好", false},
		{"介绍一下项目架构", false},
		{"", false},
	}
	for _, c := range cases {
		if got := looksLikeCodeQuestion(c.question); got != c.want {
			t.Errorf("looksLikeCodeQuestion(%q) = %v, want %v", c.question, got, c.want)
		}
	}
}

func TestExtractCodeTokens(t *testing.T) {
	cases := []struct {
		question string
		want     []string // exact expected set (order matters only for first element)
	}{
		{"FaceIdController 里获取 token 的逻辑", []string{"FaceIdController"}},
		{"createCbVirtualCustomer 为什么被删", []string{"createCbVirtualCustomer"}},
		{"`com.fg.gbpay.portal.controller.FaceIdController` 在哪", []string{"com.fg.gbpay.portal.controller.FaceIdController"}},
		{"看下 FaceIdController.java 的实现", []string{"FaceIdController.java"}},
		{"safe_cst_face_id 相关逻辑", []string{"safe_cst_face_id"}},
		// stop words and pure digits filtered.
		{"why does this work", []string{}},
		{"看下 12345 的实现", []string{}},
	}
	for _, c := range cases {
		got := extractCodeTokens(c.question)
		if len(got) != len(c.want) {
			t.Errorf("extractCodeTokens(%q) = %v, want %v", c.question, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("extractCodeTokens(%q)[%d] = %q, want %q", c.question, i, got[i], c.want[i])
			}
		}
	}
	// Token cap holds even when many symbols are named.
	got := extractCodeTokens("getToken 调用 FaceIdController 定义 createCbVirtualCustomer 逻辑 safe_cst_face_id 实现")
	if len(got) > codePrefetchMaxTokens {
		t.Errorf("too many tokens: %v (cap %d)", got, codePrefetchMaxTokens)
	}
}

// gitFixtureDir makes a real directory that resolveStatsRepoPaths will treat
// as a git repo (only a .git DIRECTORY counts) with a source file inside.
func gitFixtureDir(t *testing.T, parent, name, relFile, content string) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, relFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPrefetchCodeBlockRendersHits(t *testing.T) {
	svc, _ := setupService(t)
	root := t.TempDir()
	gitFixtureDir(t, root, "pay-portal", "src/main/java/com/fg/FaceIdController.java",
		"public class FaceIdController {\n    public void getToken() {}\n}\n")

	pid := seedProject(t, svc.db, "CBiUnion", root)

	block := svc.prefetchCodeBlock(context.Background(), pid, "FaceIdController 里获取 token 的逻辑在哪")
	if block == "" {
		t.Fatal("prefetch returned empty block for a code question")
	}
	for _, want := range []string{
		"Live source hits",
		"authoritative",
		"FaceIdController",
		"pay-portal/src/main/java/com/fg/FaceIdController.java",
		"read_source_file",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("block missing %q:\n%s", want, block)
		}
	}
}

func TestPrefetchCodeBlockSkipsNoScope(t *testing.T) {
	svc, _ := setupService(t)
	root := t.TempDir()
	gitFixtureDir(t, root, "pay-portal", "FaceIdController.java", "class FaceIdController {}\n")
	seedProject(t, svc.db, "CBiUnion", root)
	// projectID=0 must never trigger a whole-knowledge-base grep.
	if got := svc.prefetchCodeBlock(context.Background(), 0, "FaceIdController 在哪"); got != "" {
		t.Fatalf("unscoped prefetch must be empty, got:\n%s", got)
	}
}

func TestPrefetchCodeBlockSkipsNonCodeQuestion(t *testing.T) {
	svc, _ := setupService(t)
	root := t.TempDir()
	gitFixtureDir(t, root, "pay-portal", "FaceIdController.java", "class FaceIdController {}\n")
	pid := seedProject(t, svc.db, "CBiUnion", root)
	if got := svc.prefetchCodeBlock(context.Background(), pid, "昨日代码提交量"); got != "" {
		t.Fatalf("stats question must not code-prefetch, got:\n%s", got)
	}
}

func TestPrefetchCodeBlockCapped(t *testing.T) {
	svc, _ := setupService(t)
	root := t.TempDir()
	// Many matching lines for one token — the block must cap at
	// codePrefetchMaxMatches, not dump all 200.
	var sb strings.Builder
	for i := 0; i < 200; i++ {
		sb.WriteString("FaceIdController line\n")
	}
	gitFixtureDir(t, root, "pay-portal", "FaceIdController.java", sb.String())
	pid := seedProject(t, svc.db, "CBiUnion", root)

	block := svc.prefetchCodeBlock(context.Background(), pid, "FaceIdController 的逻辑在哪")
	lines := strings.Count(block, "\n- [")
	if lines > codePrefetchMaxMatches {
		t.Errorf("hit count %d exceeds cap %d", lines, codePrefetchMaxMatches)
	}
	if len(block) > codePrefetchMaxBytes {
		t.Errorf("block size %d exceeds budget %d", len(block), codePrefetchMaxBytes)
	}
}

func TestEvidenceMessagesCarryCodePrefetch(t *testing.T) {
	svc, _ := setupService(t)
	root := t.TempDir()
	gitFixtureDir(t, root, "pay-portal", "FaceIdController.java", "class FaceIdController {}\n")
	pid := seedProject(t, svc.db, "CBiUnion", root)

	question := "FaceIdController 的逻辑在哪"
	prefetch := svc.prefetchBlock(context.Background(), pid, question)
	if !strings.Contains(prefetch, "Live source hits") {
		t.Fatalf("combined prefetch lost the code block:\n%s", prefetch)
	}
	msgs := svc.evidenceMessages(context.Background(), pid, question, "", nil)
	if len(msgs) == 0 || msgs[0].Role != "system" || !strings.Contains(msgs[0].Content, "Live source hits") {
		t.Fatalf("system message missing code prefetch block: %#v", msgs)
	}
}
