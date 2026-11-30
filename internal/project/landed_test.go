package project

import (
	"errors"
	"testing"
)

// landedRepo makes a trunk that holds three lines and a ticket branch with one
// commit that changes the second line. It leaves trunk checked out and returns
// the commit of the ticket.
func landedRepo(t *testing.T) (dir, commit string) {
	t.Helper()
	dir = trunkRepo(t)
	commitFile(t, dir, "f.txt", "one\ntwo\nthree\n", "base")
	gitIn(t, dir, "checkout", "-q", "-b", "ticket")
	commitFile(t, dir, "f.txt", "one\nTICKET\nthree\n", "ticket work")
	commit = gitLine(t, dir, "rev-parse", "HEAD")
	gitIn(t, dir, "checkout", "-q", "trunk")
	return dir, commit
}

func commitAs(t *testing.T, dir, message string) {
	t.Helper()
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"commit", "-q", "-m", message)
}

func squashIntoTrunk(t *testing.T, dir, branch string) {
	t.Helper()
	gitIn(t, dir, "-c", "merge.ff=true", "merge", "--squash", "-q", branch)
	commitAs(t, dir, "squash "+branch)
}

func requireLanded(t *testing.T, dir, commit string, want bool) {
	t.Helper()
	got, err := Landed(dir, commit, "trunk")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("Landed = %v, want %v", got, want)
	}
}

func TestLandedIsFalseBeforeTheTicketLands(t *testing.T) {
	dir, commit := landedRepo(t)
	requireLanded(t, dir, commit, false)
}

func TestLandedIsFalseBeforeTheTicketLandsWhileTrunkMoved(t *testing.T) {
	dir, commit := landedRepo(t)
	commitFile(t, dir, "other.txt", "other\n", "other work")
	requireLanded(t, dir, commit, false)
}

func TestLandedAfterAMergeCommit(t *testing.T) {
	dir, commit := landedRepo(t)
	commitFile(t, dir, "other.txt", "other\n", "other work")
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"merge", "--no-ff", "-q", "-m", "merge", "ticket")
	requireLanded(t, dir, commit, true)
}

func TestLandedAfterASquashMerge(t *testing.T) {
	dir, commit := landedRepo(t)
	squashIntoTrunk(t, dir, "ticket")
	requireLanded(t, dir, commit, true)
}

func TestLandedAfterARebase(t *testing.T) {
	dir, commit := landedRepo(t)
	commitFile(t, dir, "other.txt", "other\n", "other work")
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"cherry-pick", commit)
	requireLanded(t, dir, commit, true)
}

func TestLandedAfterASquashMergeAndAnUnrelatedCommit(t *testing.T) {
	dir, commit := landedRepo(t)
	squashIntoTrunk(t, dir, "ticket")
	commitFile(t, dir, "other.txt", "other\n", "other work")
	requireLanded(t, dir, commit, true)
}

func TestLandedIsFalseAfterASquashMergeAndARevert(t *testing.T) {
	dir, commit := landedRepo(t)
	squashIntoTrunk(t, dir, "ticket")
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"revert", "--no-edit", "HEAD")
	requireLanded(t, dir, commit, false)
}

func TestLandedIsFalseAfterASquashMergeAndAChangeToTheSameLines(t *testing.T) {
	dir, commit := landedRepo(t)
	squashIntoTrunk(t, dir, "ticket")
	commitFile(t, dir, "f.txt", "one\nLATER\nthree\n", "later work")
	requireLanded(t, dir, commit, false)
}

func TestLandedChecksTheTipOfATicketWithALaterCommitUnderASquashMerge(t *testing.T) {
	dir, first := landedRepo(t)
	gitIn(t, dir, "checkout", "-q", "ticket")
	commitFile(t, dir, "f.txt", "one\nREVIEWED\nthree\n", "review change")
	tip := gitLine(t, dir, "rev-parse", "HEAD")
	gitIn(t, dir, "checkout", "-q", "trunk")
	squashIntoTrunk(t, dir, "ticket")

	requireLanded(t, dir, first, false)
	requireLanded(t, dir, tip, true)
}

func TestLandedWithARevisionGitCannotFind(t *testing.T) {
	dir, _ := landedRepo(t)
	landed, err := Landed(dir, "missing", "trunk")
	if landed {
		t.Error("a revision that Git cannot find has landed")
	}
	if !errors.Is(err, ErrUnknownCommit) {
		t.Fatalf("err = %v, want ErrUnknownCommit", err)
	}
}
