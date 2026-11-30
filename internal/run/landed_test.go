package run

import (
	"fmt"
	"os"
	"testing"

	"github.com/alcubie/delegator/internal/store"
	"github.com/alcubie/delegator/internal/testfix"
)

// land puts the work of the ready ticket on the default branch as a new commit,
// the way a squash merge does.
func land(t *testing.T, repo string, id int64) {
	t.Helper()
	testfix.CommitFileIn(t, repo, workFile, fmt.Sprintf("the work of ticket %d\n", id), "squash merge")
}

func wantAnswer(t *testing.T, got *bool, want bool) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("the answer is %v, want %v", got, want)
	}
}

func landedAnswers(t *testing.T, s *store.Store) map[int64]*bool {
	t.Helper()
	got, err := LandedAnswers(s)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func mustReady(t *testing.T, s *store.Store) []store.ReadyProject {
	t.Helper()
	ready, err := s.ReadyMerges()
	if err != nil {
		t.Fatal(err)
	}
	return ready
}

func TestLandedAnswersFindsATicketThatLanded(t *testing.T) {
	s, repo := readyStore(t)
	id := readyIn(t, s, repo, "the ticket that landed")
	landed := readyIn(t, s, repo, "the ticket that did not")
	land(t, repo, id)

	got := landedAnswers(t, s)

	wantAnswer(t, got[id], true)
	wantAnswer(t, got[landed], false)
}

func TestLandedAnswersKeepsTheLandedAnswerWhenTheDefaultBranchChangesTheLines(t *testing.T) {
	s, repo := readyStore(t)
	id := readyIn(t, s, repo, "the ticket that landed")
	land(t, repo, id)
	wantAnswer(t, landedAnswers(t, s)[id], true)
	overtake(t, repo)
	calls := countingGit(t)

	got := landedAnswers(t, s)

	wantAnswer(t, got[id], true)
	if n := calls("merge-tree"); n != 0 {
		t.Errorf("the stored answer cost %d merge-tree calls, want 0", n)
	}
}

func TestLandedAnswersChecksANotLandedTicketOnceUntilTheBranchMoves(t *testing.T) {
	s, repo := readyStore(t)
	id := readyIn(t, s, repo, "the ticket that waits")
	wantAnswer(t, landedAnswers(t, s)[id], false)
	calls := countingGit(t)

	wantAnswer(t, landedAnswers(t, s)[id], false)
	if n := calls("merge-tree"); n != 0 {
		t.Errorf("the stored answer cost %d merge-tree calls, want 0", n)
	}

	land(t, repo, id)
	wantAnswer(t, landedAnswers(t, s)[id], true)
	if n := calls("merge-tree"); n != 1 {
		t.Errorf("the move of the default branch cost %d merge-tree calls, want 1", n)
	}
}

func TestLandedAnswersChecksANotLandedTicketAgainWhenItsTipMoves(t *testing.T) {
	s, repo := readyStore(t)
	id := readyIn(t, s, repo, "the ticket with a new tip")
	wantAnswer(t, landedAnswers(t, s)[id], false)
	branch := fmt.Sprintf("delegator/%d-a-title", id)
	testfix.GitIn(t, repo, "checkout", "-q", branch)
	testfix.CommitFileIn(t, repo, workFile, "the work of the reviewer\n", "reviewer change")
	testfix.GitIn(t, repo, "checkout", "-q", "main")
	testfix.CommitFileIn(t, repo, workFile, "the work of the reviewer\n", "squash merge")
	calls := countingGit(t)

	got := landedAnswers(t, s)

	wantAnswer(t, got[id], true)
	if n := calls("merge-tree"); n != 1 {
		t.Errorf("the new tip cost %d merge-tree calls, want 1", n)
	}
}

func TestLandedAnswersGivesNilAndStoresNothingWhenGitFails(t *testing.T) {
	s, repo := readyStore(t)
	id := readyIn(t, s, repo, "the ticket of the lost project")
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}

	got := landedAnswers(t, s)

	if answer, ok := got[id]; !ok || answer != nil {
		t.Errorf("the answer is %v, present %v; want nil", answer, ok)
	}
	ready, err := s.ReadyMerges()
	if err != nil {
		t.Fatal(err)
	}
	if m := ready[0].Tickets[0]; m.LandedCommit != "" || m.NotLandedTip != "" || m.NotLandedBase != "" {
		t.Errorf("the store holds %+v, want no landed answer", m)
	}
}

func TestLandedAnswerChecksOneTicketOnly(t *testing.T) {
	s, repo := readyStore(t)
	id := readyIn(t, s, repo, "the ticket that landed")
	other := readyIn(t, s, repo, "the other ticket")
	land(t, repo, id)

	got, err := LandedAnswer(s, id)
	if err != nil {
		t.Fatal(err)
	}

	wantAnswer(t, got, true)
	for _, p := range mustReady(t, s) {
		for _, m := range p.Tickets {
			if m.ID == other && (m.NotLandedTip != "" || m.LandedCommit != "") {
				t.Errorf("the check of ticket %d stored an answer for ticket %d", id, other)
			}
		}
	}
}

func TestLandedAnswerOfAnArchivedProject(t *testing.T) {
	s, repo := readyStore(t)
	id := readyIn(t, s, repo, "the ticket that landed")
	land(t, repo, id)
	if _, err := s.ArchiveProject(repo); err != nil {
		t.Fatal(err)
	}

	got, err := LandedAnswer(s, id)
	if err != nil {
		t.Fatal(err)
	}

	wantAnswer(t, got, true)
	if answers := landedAnswers(t, s); len(answers) != 0 {
		t.Errorf("LandedAnswers = %v, want none for an archived project", answers)
	}
}

func TestFinishClearsTheLandedAnswer(t *testing.T) {
	s, repo := readyStore(t)
	id := readyIn(t, s, repo, "the ticket that landed")
	land(t, repo, id)
	wantAnswer(t, landedAnswers(t, s)[id], true)

	if err := s.FinishTicket(id, testfix.GitOut(t, repo, "rev-parse", "main"), "", ""); err != nil {
		t.Fatal(err)
	}

	if m := mustReady(t, s)[0].Tickets[0]; m.LandedCommit != "" {
		t.Errorf("the landed commit is %q after finish, want empty", m.LandedCommit)
	}
}
