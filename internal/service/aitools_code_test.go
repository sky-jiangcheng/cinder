package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// The code-reading tools (grep_code / read_source_file / list_repo_files) hand
// the model the actual source of a repository. These tests pin the two things
// that can go wrong silently: the tools reading outside the repository they
// were anchored to, and the caps that keep one call from flooding the context
// window. A tool that leaks a file, or that returns 100k matches, fails here
// rather than in someone's prompt.

// mkRepo creates a throwaway git repository (the .git directory is enough for
// resolveStatsRepoPaths) and returns its path. files maps repo-relative path
// to content.
func mkRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestWithinRootRejectsLexicalEscape(t *testing.T) {
	root := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	// The repository itself and anything beneath it are inside.
	if !withinRoot(root, root) {
		t.Error("root must be inside itself")
	}
	if !withinRoot(filepath.Join(root, "a", "b.go"), root) {
		t.Error("child must be inside")
	}
	// A sibling that merely shares the prefix is NOT inside (repo2 vs repo).
	if withinRoot(root+"2/x.go", root) {
		t.Error("prefix-sharing sibling must not count as inside")
	}
	// The classic traversal.
	if withinRoot(filepath.Join(root, "..", "etc", "passwd"), root) {
		t.Error("traversal must not count as inside")
	}
}

func TestReadSourceFileRefusesTraversal(t *testing.T) {
	root := mkRepo(t, map[string]string{"src/a.go": "package a\n"})
	svc := &Service{}

	for _, p := range []string{"../secret.txt", "src/../../secret.txt", "/etc/passwd"} {
		if _, err := svc.toolReadSourceFile(context.Background(), map[string]any{
			"repo_path": root, "file_path": p,
		}); err == nil {
			t.Errorf("file_path %q must be refused", p)
		}
	}
}

// A symlink INSIDE the repository that points outside it is the escape the
// lexical check alone cannot see. The guard must resolve it and refuse.
func TestReadSourceFileRefusesSymlinkEscape(t *testing.T) {
	root := mkRepo(t, map[string]string{"src/a.go": "package a\n"})
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("TOPSECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable on this platform: %v", err)
	}

	svc := &Service{}
	res, err := svc.toolReadSourceFile(context.Background(), map[string]any{
		"repo_path": root, "file_path": "link.txt",
	})
	if err == nil {
		t.Fatalf("symlink escaping the repo must be refused, got result: %v", res)
	}
	if !strings.Contains(err.Error(), "escapes the repository root") {
		t.Errorf("expected an escape error, got: %v", err)
	}

	// A symlink that stays INSIDE the repository is still readable: the guard
	// refuses escapes, not links.
	inner := filepath.Join(root, "src", "alias.go")
	if err := os.Symlink(filepath.Join(root, "src", "a.go"), inner); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := svc.toolReadSourceFile(context.Background(), map[string]any{
		"repo_path": root, "file_path": "src/alias.go",
	}); err != nil {
		t.Errorf("symlink inside the repo must be readable: %v", err)
	}
}

func TestReadSourceFileLineRange(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&b, "line%d\n", i)
	}
	root := mkRepo(t, map[string]string{"f.txt": b.String()})
	svc := &Service{}

	read := func(args map[string]any) (string, map[string]any, error) {
		args["repo_path"] = root
		args["file_path"] = "f.txt"
		res, err := svc.toolReadSourceFile(context.Background(), args)
		if err != nil {
			return "", nil, err
		}
		m := res.(map[string]any)
		return m["content"].(string), m, nil
	}

	// Whole file: the trailing newline yields an 11th (empty) line, which is
	// what a line count of a text file means here.
	content, meta, err := read(map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if meta["total_lines"] != 11 {
		t.Errorf("total_lines = %v, want 11", meta["total_lines"])
	}
	if !strings.Contains(content, "    1\tline1\n") || !strings.Contains(content, "   10\tline10\n") {
		t.Errorf("whole file missing numbered lines:\n%s", content)
	}
	// The echoed file name is portable too: the model may pass it back as
	// file_path on the next call.
	if f, _ := meta["file"].(string); strings.Contains(f, `\`) || f != "f.txt" {
		t.Errorf("file must be the portable relative path, got %q", f)
	}

	// A slice is inclusive on both ends.
	content, meta, err = read(map[string]any{"start_line": float64(3), "end_line": float64(5)})
	if err != nil {
		t.Fatal(err)
	}
	if meta["start_line"] != 3 || meta["end_line"] != 5 {
		t.Errorf("range = %v..%v, want 3..5", meta["start_line"], meta["end_line"])
	}
	if strings.Contains(content, "line2") || strings.Contains(content, "line6") {
		t.Errorf("range leaked lines outside 3..5:\n%s", content)
	}

	// start_line below 1 falls back to the first line instead of panicking or
	// returning an empty slice.
	for _, start := range []float64{0, -3} {
		content, meta, err = read(map[string]any{"start_line": start})
		if err != nil {
			t.Fatalf("start_line %v: %v", start, err)
		}
		if meta["start_line"] != 1 {
			t.Errorf("start_line %v should fall back to 1, got %v", start, meta["start_line"])
		}
		if !strings.Contains(content, "line1") {
			t.Errorf("start_line %v should include the first line", start)
		}
	}

	// start_line past the end lands on the trailing empty line the final
	// newline creates: a line number with nothing after it, not an error.
	content, meta, err = read(map[string]any{"start_line": float64(999)})
	if err != nil {
		t.Fatalf("start_line past end: %v", err)
	}
	for _, l := range strings.Split(strings.TrimRight(content, "\n"), "\n") {
		if l == "" {
			continue
		}
		body := strings.TrimPrefix(l, fmt.Sprintf("%5d\t", meta["total_lines"]))
		if body != "" {
			t.Errorf("range past the end should carry no text, got %q", l)
		}
	}
	if meta["start_line"].(int) > meta["total_lines"].(int) {
		t.Errorf("start_line %v should be clamped to the file length %v", meta["start_line"], meta["total_lines"])
	}

	// An end_line before start_line is an empty range too.
	content, _, err = read(map[string]any{"start_line": float64(8), "end_line": float64(2)})
	if err != nil {
		t.Fatalf("inverted range: %v", err)
	}
	if content != "" {
		t.Errorf("inverted range should be empty, got %q", content)
	}
}

func TestReadSourceFileElidesLongLines(t *testing.T) {
	long := strings.Repeat("x", codeToolMaxLineBytes+500)
	root := mkRepo(t, map[string]string{"min.js": "short\n" + long + "\n"})
	svc := &Service{}

	res, err := svc.toolReadSourceFile(context.Background(), map[string]any{
		"repo_path": root, "file_path": "min.js",
	})
	if err != nil {
		t.Fatal(err)
	}
	m := res.(map[string]any)
	if m["elided_lines"] != 1 {
		t.Errorf("elided_lines = %v, want 1", m["elided_lines"])
	}
	content := m["content"].(string)
	if !strings.Contains(content, "[elided]") {
		t.Error("long line should be marked as elided")
	}
	// The cap is per line and INCLUSIVE of the marker: one minified line can
	// never return more than the constant promises.
	for _, l := range strings.Split(strings.TrimRight(content, "\n"), "\n") {
		if len(l) > len("    2\t")+codeToolMaxLineBytes {
			t.Errorf("line is %d bytes, cap is %d: %q", len(l)-len("    2\t"), codeToolMaxLineBytes, l[:40])
		}
	}
	// The kept prefix is real source, not mojibake: a cap that cut mid-rune
	// would leave invalid UTF-8.
	if !utf8.ValidString(content) {
		t.Error("elided content is not valid UTF-8 (cap cut a multi-byte character)")
	}
}

func TestGrepCodeFindsAndTruncates(t *testing.T) {
	files := map[string]string{
		"src/a.go":            "package a\nfunc Hello() {}\n",
		"src/b.go":            "package a\nfunc hello() {}\n", // case-insensitive match
		"node_modules/x/y.js": "hello from a dependency\n",    // ignored dir
		".git/config":         "hello from vcs metadata\n",    // ignored dir
	}
	root := mkRepo(t, files)
	svc := &Service{}

	res, err := svc.toolGrepCode(context.Background(), map[string]any{
		"repo_path": root, "pattern": "HELLO",
	})
	if err != nil {
		t.Fatal(err)
	}
	m := res.(map[string]any)
	matches := m["matches"].([]string)
	if len(matches) != 2 {
		t.Fatalf("want 2 matches (ignored dirs skipped), got %d: %v", len(matches), matches)
	}
	for _, mt := range matches {
		if strings.Contains(mt, "node_modules") || strings.Contains(mt, ".git") {
			t.Errorf("ignored directory leaked into results: %s", mt)
		}
	}
	if !strings.Contains(strings.Join(matches, "\n"), "src/a.go:2: func Hello() {}") {
		t.Errorf("match should be path:line: text, got: %v", matches)
	}
	// The path is emitted with forward slashes on every platform: on Windows
	// filepath.Rel would otherwise hand the model 'src\\a.go', which it then
	// has to un-escape to use as a file_path.
	for _, mt := range matches {
		if strings.Contains(mt, `\`) {
			t.Errorf("path must use forward slashes on every platform, got: %s", mt)
		}
	}
	if m["truncated"] != false {
		t.Error("small result must not be truncated")
	}

	// file_glob narrows the same search.
	res, err = svc.toolGrepCode(context.Background(), map[string]any{
		"repo_path": root, "pattern": "package", "file_glob": "*.go",
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(res.(map[string]any)["matches"].([]string)); n != 2 {
		t.Errorf("glob *.go should keep 2 matches, got %d", n)
	}
}

func TestGrepCodeTruncatesAtCap(t *testing.T) {
	var b strings.Builder
	for i := 0; i < codeToolMaxMatches*2; i++ {
		b.WriteString("needle\n")
	}
	root := mkRepo(t, map[string]string{"many.txt": b.String()})
	svc := &Service{}

	res, err := svc.toolGrepCode(context.Background(), map[string]any{
		"repo_path": root, "pattern": "needle",
	})
	if err != nil {
		t.Fatal(err)
	}
	m := res.(map[string]any)
	if n := len(m["matches"].([]string)); n != codeToolMaxMatches {
		t.Errorf("matches = %d, want the cap %d", n, codeToolMaxMatches)
	}
	if m["truncated"] != true {
		t.Error("capped result must report truncated=true")
	}
}

func TestGrepCodeRejectsEmptyPattern(t *testing.T) {
	root := mkRepo(t, map[string]string{"a.txt": "x\n"})
	svc := &Service{}
	if _, err := svc.toolGrepCode(context.Background(), map[string]any{
		"repo_path": root, "pattern": "",
	}); err == nil {
		t.Error("an empty pattern must be refused, not matched against every line")
	}
}

func TestListRepoFilesSkipsIgnoredAndCaps(t *testing.T) {
	files := map[string]string{
		"main.go":               "package main\n",
		"src/app.go":            "package src\n",
		"node_modules/pkg/x.js": "x\n",
		"build/out.bin":         "x\n",
		".git/HEAD":             "x\n",
	}
	root := mkRepo(t, files)
	svc := &Service{}

	res, err := svc.toolListRepoFiles(context.Background(), map[string]any{"repo_path": root})
	if err != nil {
		t.Fatal(err)
	}
	m := res.(map[string]any)
	listed := m["files"].([]string)
	joined := strings.Join(listed, ",")
	if !strings.Contains(joined, "main.go") || !strings.Contains(joined, "src/app.go") {
		t.Errorf("real files missing from listing: %v", listed)
	}
	for _, bad := range []string{"node_modules", "build/", ".git/"} {
		if strings.Contains(joined, bad) {
			t.Errorf("ignored path leaked into listing: %v", listed)
		}
	}

	// dir narrows to one subtree.
	res, err = svc.toolListRepoFiles(context.Background(), map[string]any{"repo_path": root, "dir": "src"})
	if err != nil {
		t.Fatal(err)
	}
	if listed := res.(map[string]any)["files"].([]string); len(listed) != 1 || listed[0] != "src/app.go" {
		t.Errorf("dir=src should list only src/app.go, got %v", listed)
	}

	// dir cannot escape the repository.
	if _, err := svc.toolListRepoFiles(context.Background(), map[string]any{"repo_path": root, "dir": ".."}); err == nil {
		t.Error("dir=.. must be refused")
	}
}

func TestRepoRootsResolvesSingleAndParent(t *testing.T) {
	parent := t.TempDir()
	r1 := filepath.Join(parent, "r1")
	r2 := filepath.Join(parent, "r2")
	for _, r := range []string{r1, r2} {
		if err := os.MkdirAll(filepath.Join(r, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	svc := &Service{}

	roots, err := svc.repoRoots(context.Background(), r1)
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 1 || roots[0] != r1 {
		t.Errorf("a single repo must resolve to itself, got %v", roots)
	}

	// read_source_file needs exactly one root: a parent of several repos is an
	// ambiguity, not a silent "the first one".
	roots, err = svc.repoRoots(context.Background(), parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 2 {
		t.Errorf("parent should resolve to 2 repos, got %v", roots)
	}
	if _, err := resolveRootToRepo(roots, parent); err == nil {
		t.Error("multi-root resolution must be refused for a per-file tool")
	}

	// A directory with no .git at or under it resolves to ITSELF since the
	// plain-directory fallback: a Cinder-maintained project need not be a git
	// repository and the code tools read files, not history. A MISSING path
	// keeps the original error — "nothing to read" must not become a silent
	// no-op that reads as "no matches".
	plain := t.TempDir()
	roots, err = svc.repoRoots(context.Background(), plain)
	if err != nil {
		t.Fatalf("a plain directory must resolve to itself: %v", err)
	}
	if len(roots) != 1 || roots[0] != plain {
		t.Errorf("plain directory should be its own root, got %v", roots)
	}
	if _, err := svc.repoRoots(context.Background(), filepath.Join(plain, "missing")); err == nil {
		t.Error("a missing path must still be an error")
	}
}

// A long CJK line is the case the byte cap can break: 2048 bytes is not a
// character boundary in UTF-8, so a naive cut leaves a partial rune and the
// model receives mojibake instead of source.
func TestReadSourceFileElidesLongCJKLine(t *testing.T) {
	long := strings.Repeat("中", 1500) // 4500 bytes
	root := mkRepo(t, map[string]string{"doc.md": long + "\n"})
	svc := &Service{}

	res, err := svc.toolReadSourceFile(context.Background(), map[string]any{
		"repo_path": root, "file_path": "doc.md",
	})
	if err != nil {
		t.Fatal(err)
	}
	m := res.(map[string]any)
	content := m["content"].(string)
	if !utf8.ValidString(content) {
		t.Fatalf("elided CJK content is not valid UTF-8")
	}
	if !strings.Contains(content, "[elided]") {
		t.Error("long CJK line should be marked as elided")
	}
	if m["elided_lines"] != 1 {
		t.Errorf("elided_lines = %v, want 1", m["elided_lines"])
	}
}

// A Cinder-maintained project is not necessarily a git repository: imported
// sessions, plain notes folders, and parent directories holding unrelated
// material all have a RootPath with no .git at or under it. The code tools
// read files, not history, so they must still read such a directory — before
// the fallback every call answered "no git repository found" and the desktop
// ask burned its rounds without ever seeing the project (2026-12-15).
func TestCodeToolsReadPlainDirectories(t *testing.T) {
	root := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.md"),
		[]byte("# 计划\ncontact: ops@example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "run.md"),
		[]byte("run the sync job nightly\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := &Service{}

	gotAny, err := svc.toolGrepCode(context.Background(), map[string]any{
		"repo_path": root, "pattern": "ops@example.com",
	})
	if err != nil {
		t.Fatalf("grep_code on a plain directory: %v", err)
	}
	got := gotAny.(map[string]any)
	matches, _ := got["matches"].([]string)
	if len(matches) != 1 || !strings.Contains(matches[0], "notes.md") {
		t.Fatalf("matches = %v, want the notes.md hit", got["matches"])
	}

	resAny, err := svc.toolReadSourceFile(context.Background(), map[string]any{
		"repo_path": root, "file_path": "docs/run.md",
	})
	if err != nil {
		t.Fatalf("read_source_file on a plain directory: %v", err)
	}
	res := resAny.(map[string]any)
	if c, _ := res["content"].(string); !strings.Contains(c, "sync job nightly") {
		t.Fatalf("content = %q, want the file body", res["content"])
	}

	filesAny, err := svc.toolListRepoFiles(context.Background(), map[string]any{"repo_path": root})
	if err != nil {
		t.Fatalf("list_repo_files on a plain directory: %v", err)
	}
	listed, _ := filesAny.(map[string]any)["files"].([]string)
	if len(listed) == 0 {
		t.Fatalf("list_repo_files returned nothing for %s", root)
	}

	// A path that does not exist at all keeps the original, more specific
	// error — the fallback must not turn "nowhere to read" into a silent
	// success.
	if _, err := svc.toolGrepCode(context.Background(), map[string]any{
		"repo_path": filepath.Join(root, "missing"), "pattern": "x",
	}); err == nil {
		t.Fatal("a missing path must still be an error")
	}
}
