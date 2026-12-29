package git

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// ValidateBranchName rejects anything that is not a valid single branch name.
// It prevents flag injection (e.g. "--force") and ref traversal before any
// controlled git command is constructed.
func ValidateBranchName(branch string) error {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return fmt.Errorf("branch name is required")
	}
	if strings.HasPrefix(branch, "-") || strings.ContainsAny(branch, " ~^:?*[\\") || strings.Contains(branch, "..") {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	cmd := exec.Command("git", "check-ref-format", "--branch", branch)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("invalid branch name %q: %s", branch, strings.TrimSpace(string(out)))
	}
	return nil
}

// runControlled executes git without a shell, locked to one repository path.
// It never uses reset --hard, clean, fetch --force or checkout --force.
func runControlled(ctx context.Context, repoPath string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repoPath
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// ControlledFetch fetches exactly one approved branch from origin into its
// remote-tracking ref. No tags, no prune, no force; a non-fast-forward update
// is rejected by git itself rather than overwritten.
func (p *LocalGitProvider) ControlledFetch(ctx context.Context, repoPath, branch string) error {
	if err := ValidateBranchName(branch); err != nil {
		return err
	}
	_, err := runControlled(ctx, repoPath, "fetch", "--no-tags", "origin",
		"refs/heads/"+branch+":refs/remotes/origin/"+branch)
	return err
}

// ControlledCheckout switches to one approved branch while preserving local
// modifications. A dirty working tree is a hard stop (never stash, reset or
// clean on the user's behalf). If the branch only exists on origin, a tracking
// branch is created; there is no fallback to master/main on failure.
func (p *LocalGitProvider) ControlledCheckout(ctx context.Context, repoPath, branch string) error {
	if err := ValidateBranchName(branch); err != nil {
		return err
	}
	status, err := runControlled(ctx, repoPath, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return err
	}
	if strings.TrimSpace(status) != "" {
		return fmt.Errorf("working tree has local changes; preserve them before checkout")
	}
	if _, err := runControlled(ctx, repoPath, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		_, err = runControlled(ctx, repoPath, "checkout", branch)
		return err
	}
	if _, err := runControlled(ctx, repoPath, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+branch); err != nil {
		return fmt.Errorf("branch %q is not available locally or on origin", branch)
	}
	_, err = runControlled(ctx, repoPath, "checkout", "-b", branch, "--track", "origin/"+branch)
	return err
}
