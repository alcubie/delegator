package project

import (
	"testing"
)

// tipRepo returns a repository on trunk with a ticket branch that holds one
// commit, the recorded commit.
func tipRepo(t *testing.T) (dir, recorded string) {
	t.Helper()
	dir = trunkRepo(t)
	commitIn(t, dir)
	gitIn(t, dir, "switch", "-q", "-c", "ticket")
	commitIn(t, dir)
	recorded = gitLine(t, dir, "rev-parse", "HEAD")
	gitIn(t, dir, "switch", "-q", "trunk")
	return dir, recorded
}

// addCommitOn adds an empty commit to branch and returns it, leaving trunk
// checked out.
func addCommitOn(t *testing.T, dir, branch string) string {
	t.Helper()
	gitIn(t, dir, "switch", "-q", branch)
	commitIn(t, dir)
	tip := gitLine(t, dir, "rev-parse", "HEAD")
	gitIn(t, dir, "switch", "-q", "trunk")
	return tip
}

func wantTip(t *testing.T, dir, recorded, want string) {
	t.Helper()
	got, err := TicketTip(dir, "ticket", recorded)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("TicketTip = %s, want %s", got, want)
	}
}

func TestTicketTipIsTheRecordedCommitOnAnUnchangedBranch(t *testing.T) {
	dir, recorded := tipRepo(t)
	wantTip(t, dir, recorded, recorded)
}

func TestTicketTipFollowsACommitAddedAfterTheRecordedOne(t *testing.T) {
	dir, recorded := tipRepo(t)
	tip := addCommitOn(t, dir, "ticket")
	wantTip(t, dir, recorded, tip)
}

func TestTicketTipTakesACommitOnOriginAlone(t *testing.T) {
	dir, recorded := tipRepo(t)
	tip := addCommitOn(t, dir, "ticket")
	gitIn(t, dir, "update-ref", "refs/remotes/origin/ticket", tip)
	gitIn(t, dir, "branch", "-f", "ticket", recorded)
	wantTip(t, dir, recorded, tip)
}

func TestTicketTipTakesTheConfiguredUpstream(t *testing.T) {
	dir, recorded := tipRepo(t)
	tip := addCommitOn(t, dir, "ticket")
	gitIn(t, dir, "update-ref", "refs/remotes/fork/ticket", tip)
	gitIn(t, dir, "branch", "-f", "ticket", recorded)
	gitIn(t, dir, "config", "remote.fork.url", "nowhere")
	gitIn(t, dir, "config", "remote.fork.fetch", "+refs/heads/*:refs/remotes/fork/*")
	gitIn(t, dir, "config", "branch.ticket.remote", "fork")
	gitIn(t, dir, "config", "branch.ticket.merge", "refs/heads/ticket")
	wantTip(t, dir, recorded, tip)
}

func TestTicketTipKeepsALocalTipThatTheUpstreamLacks(t *testing.T) {
	dir, recorded := tipRepo(t)
	gitIn(t, dir, "update-ref", "refs/remotes/origin/ticket", recorded)
	tip := addCommitOn(t, dir, "ticket")
	wantTip(t, dir, recorded, tip)
}

func TestTicketTipFindsACommitOnADeletedLocalBranch(t *testing.T) {
	dir, recorded := tipRepo(t)
	tip := addCommitOn(t, dir, "ticket")
	gitIn(t, dir, "update-ref", "refs/remotes/origin/ticket", tip)
	gitIn(t, dir, "branch", "-D", "ticket")
	wantTip(t, dir, recorded, tip)
}

func TestTicketTipIsTheRecordedCommitWithoutEitherBranch(t *testing.T) {
	dir, recorded := tipRepo(t)
	gitIn(t, dir, "branch", "-D", "ticket")
	wantTip(t, dir, recorded, recorded)
}

func TestTicketTipIgnoresARebasedBranch(t *testing.T) {
	dir, recorded := tipRepo(t)
	gitIn(t, dir, "switch", "-q", "ticket")
	gitIn(t, dir, "reset", "-q", "--hard", "trunk")
	commitIn(t, dir)
	gitIn(t, dir, "switch", "-q", "trunk")
	wantTip(t, dir, recorded, recorded)
}
