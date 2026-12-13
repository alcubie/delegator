package project

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeHook(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, ".git", "hooks", name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil { //nolint:gosec
		t.Fatal(err)
	}
}

func useMergeFastForward(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "merge.ff")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
}

func headOf(t *testing.T, dir string) string {
	t.Helper()
	return gitLine(t, dir, "rev-parse", "HEAD")
}

func TestMergeFastForwardsTheBranch(t *testing.T) {
	useIdentity(t)
	useMergeFastForward(t)
	dir, commit := landedRepo(t)
	if err := Merge(dir, "ticket", "trunk"); err != nil {
		t.Fatal(err)
	}
	if got := headOf(t, dir); got != commit {
		t.Errorf("HEAD = %s, want %s", got, commit)
	}
}

func TestMergeMakesAMergeCommitWhenTrunkMoved(t *testing.T) {
	useIdentity(t)
	dir, commit := landedRepo(t)
	commitFile(t, dir, "other.txt", "other\n", "other work")
	if err := Merge(dir, "ticket", "trunk"); err != nil {
		t.Fatal(err)
	}
	if parents := gitLine(t, dir, "rev-list", "--parents", "-n1", "HEAD"); len(strings.Fields(parents)) != 3 {
		t.Errorf("HEAD is not a merge commit: %s", parents)
	}
	requireLanded(t, dir, commit, true)
}

func TestMergeRefusesAMissingBranch(t *testing.T) {
	dir, _ := landedRepo(t)
	before := headOf(t, dir)
	if err := Merge(dir, "nope", "trunk"); !errors.Is(err, ErrBranchMissing) {
		t.Fatalf("err = %v, want ErrBranchMissing", err)
	}
	if headOf(t, dir) != before {
		t.Error("HEAD moved")
	}
}

func TestMergeRefusesOffTheDefaultBranch(t *testing.T) {
	dir, _ := landedRepo(t)
	gitIn(t, dir, "checkout", "-q", "ticket")
	before := headOf(t, dir)
	if err := Merge(dir, "ticket", "trunk"); !errors.Is(err, ErrNotOnDefaultBranch) {
		t.Fatalf("err = %v, want ErrNotOnDefaultBranch", err)
	}
	if headOf(t, dir) != before {
		t.Error("HEAD moved")
	}
}

func TestMergeRefusesADetachedHead(t *testing.T) {
	dir, _ := landedRepo(t)
	gitIn(t, dir, "checkout", "-q", "--detach")
	if err := Merge(dir, "ticket", "trunk"); !errors.Is(err, ErrNotOnDefaultBranch) {
		t.Fatalf("err = %v, want ErrNotOnDefaultBranch", err)
	}
}

func TestMergeRefusesChangesToAFileTheBranchChanges(t *testing.T) {
	dir, _ := landedRepo(t)
	writeFile(t, dir, "f.txt", "dirty\n")
	err := Merge(dir, "ticket", "trunk")
	if !errors.Is(err, ErrCheckoutDirty) || !strings.Contains(err.Error(), "f.txt") {
		t.Fatalf("err = %v, want ErrCheckoutDirty naming f.txt", err)
	}
	if got := gitLine(t, dir, "status", "--porcelain"); got != "M f.txt" {
		t.Errorf("status = %q, want the change kept", got)
	}
}

func TestMergeRefusesStagedChangesToAFileTheBranchChanges(t *testing.T) {
	dir, _ := landedRepo(t)
	writeFile(t, dir, "f.txt", "dirty\n")
	gitIn(t, dir, "add", "f.txt")
	if err := Merge(dir, "ticket", "trunk"); !errors.Is(err, ErrCheckoutDirty) {
		t.Fatalf("err = %v, want ErrCheckoutDirty", err)
	}
}

func TestMergeKeepsLocalChangesToAFileTheBranchLeavesAlone(t *testing.T) {
	useIdentity(t)
	dir, _ := landedRepo(t)
	commitFile(t, dir, "other.txt", "other\n", "other work")
	writeFile(t, dir, "other.txt", "local\n")
	if err := Merge(dir, "ticket", "trunk"); err != nil {
		t.Fatal(err)
	}
	if got := gitLine(t, dir, "status", "--porcelain"); got != "M other.txt" {
		t.Errorf("status = %q, want an unstaged change to other.txt", got)
	}
}

func TestMergeKeepsLocalChangesWhenAHookUndoesTheMerge(t *testing.T) {
	useIdentity(t)
	dir, _ := landedRepo(t)
	commitFile(t, dir, "other.txt", "other\n", "other work")
	writeFile(t, dir, "other.txt", "local\n")
	writeHook(t, dir, "pre-merge-commit", "exit 1")
	before := headOf(t, dir)
	if err := Merge(dir, "ticket", "trunk"); err == nil {
		t.Fatal("want the hook to fail the merge")
	}
	if headOf(t, dir) != before {
		t.Error("head moved")
	}
	if got := gitLine(t, dir, "status", "--porcelain"); got != "M other.txt" {
		t.Errorf("status = %q, want the local change kept", got)
	}
	if got := gitLine(t, dir, "show", ":other.txt"); got != "other" {
		t.Errorf("index = %q, want the index reset", got)
	}
}

func TestMergeAllowsAnUntrackedFile(t *testing.T) {
	useIdentity(t)
	dir, _ := landedRepo(t)
	writeFile(t, dir, "scratch.txt", "x\n")
	if err := Merge(dir, "ticket", "trunk"); err != nil {
		t.Fatal(err)
	}
}

func TestMergeRefusesAConflictAndLeavesTheCheckout(t *testing.T) {
	dir, _ := landedRepo(t)
	commitFile(t, dir, "f.txt", "one\nTRUNK\nthree\n", "trunk work")
	before := headOf(t, dir)
	if err := Merge(dir, "ticket", "trunk"); !errors.Is(err, ErrMergeConflict) {
		t.Fatalf("err = %v, want ErrMergeConflict", err)
	}
	if headOf(t, dir) != before || gitLine(t, dir, "status", "--porcelain") != "" {
		t.Error("checkout changed")
	}
}

func TestMergeAbortsAndReturnsTheOutputWhenAHookFails(t *testing.T) {
	useIdentity(t)
	dir, _ := landedRepo(t)
	commitFile(t, dir, "other.txt", "other\n", "other work")
	writeHook(t, dir, "pre-merge-commit", "echo hook says no >&2\nexit 1")
	before := headOf(t, dir)
	err := Merge(dir, "ticket", "trunk")
	if err == nil || !strings.Contains(err.Error(), "hook says no") {
		t.Fatalf("err = %v, want the output of the hook", err)
	}
	if headOf(t, dir) != before || gitLine(t, dir, "status", "--porcelain") != "" {
		t.Error("checkout changed")
	}
}

func TestMergeStopsASlowHookAndAbortsAfterTheTimeLimit(t *testing.T) {
	useIdentity(t)
	old := mergeTimeout
	mergeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { mergeTimeout = old })
	dir, _ := landedRepo(t)
	commitFile(t, dir, "other.txt", "other\n", "other work")
	writeHook(t, dir, "pre-merge-commit", "sleep 30")
	before := headOf(t, dir)
	start := time.Now()
	err := Merge(dir, "ticket", "trunk")
	if !errors.Is(err, ErrMergeTimedOut) || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("err = %v, want ErrMergeTimedOut naming the terminal", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Error("Merge waited for the hook")
	}
	if headOf(t, dir) != before || gitLine(t, dir, "status", "--porcelain") != "" {
		t.Error("checkout changed")
	}
}

func TestMergeClosesStandardInput(t *testing.T) {
	useIdentity(t)
	dir, _ := landedRepo(t)
	commitFile(t, dir, "other.txt", "other\n", "other work")
	writeHook(t, dir, "pre-merge-commit", "cat >/dev/null")
	if err := Merge(dir, "ticket", "trunk"); err != nil {
		t.Fatal(err)
	}
}
