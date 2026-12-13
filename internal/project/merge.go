package project

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// ErrBranchMissing shows that the local branch to merge does not exist.
var ErrBranchMissing = errors.New("the branch does not exist")

// ErrNotOnDefaultBranch shows that the project checkout is on another branch
// than the one to merge into.
var ErrNotOnDefaultBranch = errors.New("the project checkout is not on the default branch")

// ErrMergeConflict shows that the branch does not merge cleanly.
var ErrMergeConflict = errors.New("the branch does not merge cleanly")

// ErrMergeTimedOut shows that Git did not finish the merge within the time
// limit.
var ErrMergeTimedOut = errors.New("the merge took too long; do it in the terminal")

var mergeTimeout = 60 * time.Second

// Merge merges branch into the default branch, which must be checked out in
// root, with the Git configuration of the person. It doesn't push and doesn't
// squash. It refuses before it changes anything when the branch is missing,
// root is on another branch, a tracked file with uncommitted changes in root is
// also changed by the branch since the merge base, or the branch conflicts.
// Other uncommitted changes stay in place, also after a merge that Merge
// undoes. When git merge fails, Merge undoes it and returns what Git wrote.
func Merge(root, branch, into string) error {
	if err := requireBranch(root, branch); err != nil {
		return err
	}
	current, err := gitOutput(root, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			return err
		}
		current = ""
	}
	if current != into {
		return fmt.Errorf("%w: it is on %q, not %q", ErrNotOnDefaultBranch, current, into)
	}
	if err := requireNoOverlap(root, branch, into); err != nil {
		return err
	}
	if err := requireMergesCleanly(root, branch, into); err != nil {
		return err
	}
	before, err := gitOutput(root, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	return runMerge(root, branch, before)
}

// CheckMergeable returns the refusal of Merge that depends on the branch alone:
// ErrBranchMissing when the local branch is gone, and ErrMergeConflict when its
// tip doesn't merge cleanly into the default branch. The state of the checkout
// in root plays no part.
func CheckMergeable(root, branch, into string) error {
	if err := requireBranch(root, branch); err != nil {
		return err
	}
	return requireMergesCleanly(root, branch, into)
}

func requireBranch(root, branch string) error {
	if _, err := gitOutput(root, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}"); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return fmt.Errorf("%w: %s", ErrBranchMissing, branch)
		}
		return err
	}
	return nil
}

func requireNoOverlap(root, branch, into string) error {
	local, err := changedFiles(root, "HEAD")
	if err != nil || len(local) == 0 {
		return err
	}
	base, err := gitOutput(root, "merge-base", "HEAD", "refs/heads/"+branch)
	if err != nil {
		return err
	}
	theirs, err := changedFiles(root, base, "refs/heads/"+branch)
	if err != nil {
		return err
	}
	var shared []string
	for _, f := range theirs {
		if slices.Contains(local, f) {
			shared = append(shared, f)
		}
	}
	if len(shared) > 0 {
		return fmt.Errorf("the checkout of %s has changes to files that %s also changes (%s): %w",
			into, branch, strings.Join(shared, ", "), ErrCheckoutDirty)
	}
	return nil
}

func changedFiles(root string, revs ...string) ([]string, error) {
	args := append([]string{"diff", "--name-only", "--no-renames", "-z"}, revs...)
	out, err := gitOutput(root, args...)
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(strings.TrimRight(out, "\x00"), "\x00"), nil
}

func requireMergesCleanly(root, branch, into string) error {
	clean, err := MergesCleanly(root, "refs/heads/"+branch, into)
	if err != nil {
		return err
	}
	if !clean {
		return fmt.Errorf("%w: %s into %s", ErrMergeConflict, branch, into)
	}
	return nil
}

func runMerge(root, branch, before string) error {
	cmd := Command(root, "merge", "--no-edit", branch)
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return ErrGitNotOnPath
		}
		return err
	}
	var timedOut atomic.Bool
	timer := time.AfterFunc(mergeTimeout, func() {
		timedOut.Store(true)
		_ = cmd.Process.Kill()
	})
	err := cmd.Wait()
	timer.Stop()
	if err == nil {
		return nil
	}
	abortMerge(root, before)
	if timedOut.Load() {
		return ErrMergeTimedOut
	}
	if msg := strings.TrimSpace(out.String()); msg != "" {
		return fmt.Errorf("%s: %w", msg, err)
	}
	return err
}

// abortMerge undoes a merge that stopped. A merge without a conflict has no
// MERGE_HEAD while its hook runs, so git merge --abort has nothing to abort and
// the index is reset to the commit the merge started from instead.
func abortMerge(root, before string) {
	if _, err := gitOutput(root, "rev-parse", "--quiet", "--verify", "MERGE_HEAD"); err == nil {
		_, _ = gitOutput(root, "merge", "--abort")
		return
	}
	if head, err := gitOutput(root, "rev-parse", "HEAD"); err == nil && head == before {
		_, _ = gitOutput(root, "reset", "--merge", before)
	}
}
