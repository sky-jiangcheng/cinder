package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=tester", "GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=tester", "GIT_COMMITTER_EMAIL=tester@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

// setupRemoteAndClone creates a bare origin with "main" and an approved
// "feature/approved" branch plus a local clone checked out at main.
func setupRemoteAndClone(t *testing.T) (origin, clone string) {
	t.Helper()
	root := t.TempDir()
	origin = filepath.Join(root, "origin.git")
	clone = filepath.Join(root, "clone")
	gitRun(t, root, "init", "-q", "--bare", "-b", "main", origin)
	seed := initRepo(t)
	gitRun(t, seed, "checkout", "-q", "-b", "feature/approved")
	if err := os.WriteFile(filepath.Join(seed, "feature.txt"), []byte("approved work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitRun(t, seed, "add", ".")
	gitRun(t, seed, "commit", "-q", "-m", "feature work")
	gitRun(t, seed, "remote", "add", "origin", origin)
	gitRun(t, seed, "push", "-q", "origin", "main", "feature/approved")
	gitRun(t, root, "clone", "-q", origin, clone)
	gitRun(t, clone, "config", "user.name", "tester")
	gitRun(t, clone, "config", "user.email", "tester@example.com")
	return origin, clone
}

func TestValidateBranchName(t *testing.T) {
	for _, bad := range []string{"", "--force", "main..other", "a b", "main~1", "-b"} {
		if err := ValidateBranchName(bad); err == nil {
			t.Errorf("ValidateBranchName(%q) should fail", bad)
		}
	}
	if err := ValidateBranchName("feature/approved"); err != nil {
		t.Fatalf("valid branch rejected: %v", err)
	}
}

func TestControlledFetchAndCheckout(t *testing.T) {
	_, clone := setupRemoteAndClone(t)
	p := NewLocalGitProvider()
	ctx := context.Background()

	if err := p.ControlledFetch(ctx, clone, "feature/approved"); err != nil {
		t.Fatalf("ControlledFetch: %v", err)
	}
	refs := gitRun(t, clone, "for-each-ref", "--format=%(refname)", "refs/remotes/origin")
	if !strings.Contains(refs, "refs/remotes/origin/feature/approved") {
		t.Fatalf("approved tracking ref missing: %s", refs)
	}
	if err := p.ControlledCheckout(ctx, clone, "feature/approved"); err != nil {
		t.Fatalf("ControlledCheckout: %v", err)
	}
	head := gitRun(t, clone, "symbolic-ref", "--short", "HEAD")
	if strings.TrimSpace(head) != "feature/approved" {
		t.Fatalf("HEAD = %q, want feature/approved", head)
	}
	if _, err := os.Stat(filepath.Join(clone, "feature.txt")); err != nil {
		t.Fatalf("checked-out feature content missing: %v", err)
	}
}

func TestControlledCheckoutPreservesLocalChangesAndNeverFallsBack(t *testing.T) {
	_, clone := setupRemoteAndClone(t)
	p := NewLocalGitProvider()
	ctx := context.Background()
	if err := p.ControlledFetch(ctx, clone, "feature/approved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clone, "README.md"), []byte("local edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := p.ControlledCheckout(ctx, clone, "feature/approved")
	if err == nil || !strings.Contains(err.Error(), "local changes") {
		t.Fatalf("dirty working tree must block checkout, got %v", err)
	}
	got, err := os.ReadFile(filepath.Join(clone, "README.md"))
	if err != nil || string(got) != "local edit\n" {
		t.Fatalf("local modification was clobbered: %q %v", got, err)
	}
	head := strings.TrimSpace(gitRun(t, clone, "symbolic-ref", "--short", "HEAD"))
	if head != "main" {
		t.Fatalf("failed checkout must not switch branches, HEAD = %q", head)
	}
	// An unapproved / missing branch must fail without falling back to main.
	if err := os.Remove(filepath.Join(clone, "README.md")); err != nil {
		t.Fatal(err)
	}
	gitRun(t, clone, "checkout", "-q", "--", "README.md")
	if err := p.ControlledCheckout(ctx, clone, "feature/unapproved"); err == nil {
		t.Fatal("checkout of an unapproved branch must fail")
	}
	head = strings.TrimSpace(gitRun(t, clone, "symbolic-ref", "--short", "HEAD"))
	if head != "main" {
		t.Fatalf("HEAD moved to %q on failure", head)
	}
}
