package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alcubie/delegator/internal/project"
	"github.com/alcubie/delegator/internal/store"
	"github.com/alcubie/delegator/internal/testfix"
)

func mergeReady(t *testing.T) (dataDir string, id int64, repo string, s *store.Store) {
	t.Helper()
	testfix.UseGitIdentity(t)
	dataDir = t.TempDir()
	s, id, repo = readyTicket(t, dataDir)
	commitReadyWork(t, s, dataDir, id)
	return dataDir, id, repo, s
}

func merge(t *testing.T, dataDir, repo string, id int64) error {
	t.Helper()
	_, err := runIn(t, dataDir, repo, "ticket", "merge", fmt.Sprint(id))
	return err
}

func mergeActionReason(t *testing.T, dataDir, repo string, id int64, applicable bool) string {
	t.Helper()
	action := actionIn(t, dataDir, repo, id, "merge")
	if action["applicable"] != applicable {
		t.Errorf("actions.merge.applicable = %#v, want %v", action["applicable"], applicable)
	}
	return refusalIn(t, dataDir, repo, id, "merge")
}

func TestMergeMergesTheBranchAndLeavesTheTicketReady(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)
	ticket := testfix.ReadTicket(t, dataDir, id)

	out, err := runIn(t, dataDir, repo, "ticket", "merge", fmt.Sprint(id))
	if err != nil {
		t.Fatal(err)
	}
	if out != "" {
		t.Errorf("out = %q, want nothing", out)
	}
	if _, err := os.Stat(filepath.Join(repo, ticketWorkFile)); err != nil {
		t.Errorf("the merged file is not in the checkout: %v", err)
	}
	if got := testfix.ReadTicket(t, dataDir, id).Status; got != store.Ready {
		t.Errorf("status = %q, want %q", got, store.Ready)
	}
	landed, err := project.Landed(repo, ticket.Branch, ticket.Project.DefaultBranch)
	if err != nil || !landed {
		t.Errorf("landed = %v, err = %v, want landed", landed, err)
	}
}

func TestMergeIncludesACommitAddedAfterFinish(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)
	testfix.CommitFileIn(t, filepath.Join(dataDir, "worktrees", fmt.Sprint(id)), "later.txt", "later\n", "later work")

	if err := merge(t, dataDir, repo, id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, "later.txt")); err != nil {
		t.Errorf("the commit added after finish is not merged: %v", err)
	}
}

func TestMergeRefusesATicketThatIsNotReady(t *testing.T) {
	testfix.UseGitIdentity(t)
	dataDir := t.TempDir()
	_, id, repo := queuedTicket(t, dataDir)

	err := merge(t, dataDir, repo, id)
	if !errors.Is(err, errNotReady) || ErrorCode(err) != codeNotReady {
		t.Errorf("err = %v, want errNotReady", err)
	}
}

func TestMergeRefusesATicketThatLanded(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)
	if err := merge(t, dataDir, repo, id); err != nil {
		t.Fatal(err)
	}

	err := merge(t, dataDir, repo, id)
	if !errors.Is(err, errAlreadyLanded) || !strings.Contains(err.Error(), "dg ticket accept") {
		t.Errorf("err = %v, want errAlreadyLanded that names accept", err)
	}
}

func TestMergeRefusesWhenTheCheckoutIsNotOnTheDefaultBranch(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)
	testfix.GitIn(t, repo, "switch", "-q", "-c", "elsewhere")

	err := merge(t, dataDir, repo, id)
	if !errors.Is(err, project.ErrNotOnDefaultBranch) || !strings.Contains(err.Error(), "git switch") {
		t.Errorf("err = %v, want ErrNotOnDefaultBranch with the step for the terminal", err)
	}
}

func TestMergeRefusesWhenTheCheckoutHasUncommittedChanges(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)
	testfix.CommitFileIn(t, repo, ticketWorkFile, "one\n", "add the file the ticket changes")
	tracked := filepath.Join(repo, ticketWorkFile)
	if err := os.WriteFile(tracked, []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := merge(t, dataDir, repo, id)
	if !errors.Is(err, project.ErrCheckoutDirty) {
		t.Errorf("err = %v, want ErrCheckoutDirty", err)
	}
}

func TestMergeRefusesWhenTheBranchIsGone(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)
	ticket := testfix.ReadTicket(t, dataDir, id)
	testfix.GitIn(t, repo, "worktree", "remove", "--force", filepath.Join(dataDir, "worktrees", fmt.Sprint(id)))
	testfix.GitIn(t, repo, "branch", "-D", ticket.Branch)

	err := merge(t, dataDir, repo, id)
	if !errors.Is(err, project.ErrBranchMissing) {
		t.Errorf("err = %v, want ErrBranchMissing", err)
	}
}

func TestMergeRefusesAConflictAndLeavesTheCheckoutAsItWas(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)
	testfix.CommitFileIn(t, repo, ticketWorkFile, "another change\n", "conflicting work")
	before := testfix.GitOut(t, repo, "rev-parse", "HEAD")

	err := merge(t, dataDir, repo, id)
	if !errors.Is(err, project.ErrMergeConflict) || !strings.Contains(err.Error(), "git merge") {
		t.Errorf("err = %v, want ErrMergeConflict with the step for the terminal", err)
	}
	if after := testfix.GitOut(t, repo, "rev-parse", "HEAD"); after != before {
		t.Errorf("HEAD = %s, want %s", after, before)
	}
}

func TestMergeAdvisesTheTerminalOnATimeLimit(t *testing.T) {
	ticket := store.Ticket{ID: 7, Branch: "b", Project: store.Project{Path: "/p", DefaultBranch: "main"}}
	err := withMergeAdvice(project.ErrMergeTimedOut, ticket)
	if ErrorCode(err) != codeMergeTimedOut || !strings.Contains(err.Error(), "git merge b") {
		t.Errorf("err = %v, code = %d", err, ErrorCode(err))
	}
}

func TestMergeIsAnRPCMethod(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)
	request := fmt.Sprintf(`{"jsonrpc":"2.0","method":"ticket.merge","params":{"args":[%d]},"id":1}`, id)

	out, err := rpcIn(t, dataDir, repo, request)
	if err != nil {
		t.Fatal(err)
	}
	response := rpcObject(t, out)
	result, _ := response["result"].(map[string]any)
	if response["error"] != nil || result["id"] != float64(id) {
		t.Errorf("response = %#v, want the ticket id", response)
	}
}

func TestShowReportsMergeAvailableForAReadyTicket(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)

	assertAvailable(t, dataDir, repo, id, "merge")
}

func TestShowReportsMergeInapplicableForATicketThatIsNotReady(t *testing.T) {
	testfix.UseGitIdentity(t)
	dataDir := t.TempDir()
	_, id, repo := queuedTicket(t, dataDir)

	reason := mergeActionReason(t, dataDir, repo, id, false)
	if !strings.Contains(reason, errNotReady.Error()) {
		t.Errorf("reason = %q, want errNotReady", reason)
	}
}

func TestShowReportsMergeUnavailableForATicketThatLanded(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)
	if err := merge(t, dataDir, repo, id); err != nil {
		t.Fatal(err)
	}

	reason := mergeActionReason(t, dataDir, repo, id, true)
	if !strings.Contains(reason, errAlreadyLanded.Error()) {
		t.Errorf("reason = %q, want errAlreadyLanded", reason)
	}
}

func TestShowReportsMergeUnavailableWhenTheBranchIsGone(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)
	ticket := testfix.ReadTicket(t, dataDir, id)
	testfix.GitIn(t, repo, "worktree", "remove", "--force", filepath.Join(dataDir, "worktrees", fmt.Sprint(id)))
	testfix.GitIn(t, repo, "branch", "-D", ticket.Branch)

	reason := mergeActionReason(t, dataDir, repo, id, true)
	if !strings.Contains(reason, project.ErrBranchMissing.Error()) {
		t.Errorf("reason = %q, want ErrBranchMissing", reason)
	}
}

func TestShowReportsMergeUnavailableOnAConflict(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)
	testfix.CommitFileIn(t, repo, ticketWorkFile, "another change\n", "conflicting work")

	reason := mergeActionReason(t, dataDir, repo, id, true)
	if !strings.Contains(reason, project.ErrMergeConflict.Error()) {
		t.Errorf("reason = %q, want ErrMergeConflict", reason)
	}
}

func TestShowChecksTheTipOfTheBranchForMerge(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)
	testfix.CommitFileIn(t, repo, "later.txt", "trunk\n", "trunk work")
	testfix.CommitFileIn(t, filepath.Join(dataDir, "worktrees", fmt.Sprint(id)), "later.txt", "branch\n", "later work")

	if got := mergeAnswerIn(t, dataDir, repo, id); got != true {
		t.Errorf("merges_cleanly = %#v, want true for the recorded commit", got)
	}
	reason := mergeActionReason(t, dataDir, repo, id, true)
	if !strings.Contains(reason, project.ErrMergeConflict.Error()) {
		t.Errorf("reason = %q, want ErrMergeConflict for the tip", reason)
	}
}

func TestShowLeavesTheStateOfTheCheckoutOutOfMerge(t *testing.T) {
	dataDir, id, repo, _ := mergeReady(t)
	testfix.GitIn(t, repo, "switch", "-q", "-c", "elsewhere")

	assertAvailable(t, dataDir, repo, id, "merge")
}

func TestMergeRecordsAMergeEventWithTheNewTipOfTheDefaultBranch(t *testing.T) {
	dataDir, id, repo, s := mergeReady(t)
	into := testfix.ReadTicket(t, dataDir, id).Project.DefaultBranch

	if err := merge(t, dataDir, repo, id); err != nil {
		t.Fatal(err)
	}

	events, err := s.Events(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Kind != store.EventMerge {
		t.Fatalf("events = %v, want one merge event", events)
	}
	var detail map[string]string
	if err := json.Unmarshal(events[0].Detail, &detail); err != nil {
		t.Fatal(err)
	}
	tip := testfix.GitOut(t, repo, "rev-parse", into)
	if detail["into"] != into || detail["commit"] != tip || len(detail) != 2 {
		t.Errorf("detail = %v, want into %s and commit %s", detail, into, tip)
	}
}

func TestMergeRecordsNoEventWhenTheMergeIsRefused(t *testing.T) {
	dataDir, id, repo, s := mergeReady(t)
	testfix.GitIn(t, repo, "switch", "-q", "-c", "elsewhere")

	if err := merge(t, dataDir, repo, id); err == nil {
		t.Fatal("the merge succeeded, want a refusal")
	}
	if events, err := s.Events(id); err != nil || len(events) != 0 {
		t.Errorf("events = %v, err = %v, want none", events, err)
	}
}
