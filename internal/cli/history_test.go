package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/alcubie/delegator/internal/store"
	"github.com/alcubie/delegator/internal/testfix"
)

func historyTicket(t *testing.T, dataDir, repo string, withRun bool) int64 {
	t.Helper()
	id, err := ticketIn(t, dataDir, repo, "Keep a timeline", "")
	if err != nil {
		t.Fatal(err)
	}
	if !withRun {
		return id
	}
	s := testfix.OpenStore(t, dataDir)
	if err := s.SaveAgent(store.Agent{Name: "history-agent", Argv: []string{"history-agent"}}); err != nil {
		t.Fatal(err)
	}
	agentID, err := s.AgentID("history-agent")
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.Claim(id, "delegator/history", agentID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EndRun(run, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AddEvent(id, store.EventMerge, map[string]string{"into": "main", "commit": "abc1234def"}); err != nil {
		t.Fatal(err)
	}
	return id
}

func historyKinds(t *testing.T, entries []any) []string {
	t.Helper()
	var kinds []string
	for _, e := range entries {
		kinds = append(kinds, e.(map[string]any)["kind"].(string))
	}
	return kinds
}

func TestTicketHistoryListsTransitionRunAndEventInOrder(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	id := historyTicket(t, dataDir, repo, true)

	doc := rpcDocument(t, dataDir, repo, "ticket.history", fmt.Sprint(id))
	entries := doc["entries"].([]any)
	kinds := historyKinds(t, entries)
	want := []string{"status", "status", "run_started", "run_ended", "merge"}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	first := entries[0].(map[string]any)["detail"].(map[string]any)
	if first["from"] != nil || first["to"] != "queued" {
		t.Errorf("first detail = %v, want creation as queued", first)
	}
	started := entries[2].(map[string]any)["detail"].(map[string]any)
	if started["agent"] != "history-agent" {
		t.Errorf("run start detail = %v", started)
	}
	merge := entries[4].(map[string]any)["detail"].(map[string]any)
	if merge["into"] != "main" || merge["commit"] != "abc1234def" {
		t.Errorf("merge detail = %v", merge)
	}

	out, err := runIn(t, dataDir, repo, "ticket", "history", fmt.Sprint(id))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i, sentence := range []string{
		"Created as queued", "Status queued → running", "Run 1 started with history-agent",
		"Run 1 ended with exit code 0", "Merged into main (abc1234)",
	} {
		if i >= len(lines) || !strings.HasSuffix(lines[i], sentence) {
			t.Errorf("line %d, want suffix %q:\n%s", i, sentence, out)
		}
	}
}

func TestTicketHistoryWithoutRunsOrEventsListsTransitions(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	id := historyTicket(t, dataDir, repo, false)

	doc := rpcDocument(t, dataDir, repo, "ticket.history", fmt.Sprint(id))
	if kinds := historyKinds(t, doc["entries"].([]any)); len(kinds) != 1 || kinds[0] != "status" {
		t.Errorf("kinds = %v, want one status", kinds)
	}
	out, err := runIn(t, dataDir, repo, "ticket", "history", fmt.Sprint(id))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.TrimSpace(out), "Created as queued") || strings.Count(out, "\n") != 1 {
		t.Errorf("output = %q", out)
	}
}

func TestTicketHistoryRejectsMissingTicket(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	for _, args := range [][]string{
		{"ticket", "history"}, {"ticket", "history", "0"}, {"ticket", "history", "9999"},
	} {
		if _, err := runIn(t, dataDir, repo, args...); err == nil {
			t.Errorf("dg %v gave no error", args)
		}
	}
}

func TestTicketHistoryUnknownKindPrintsItsName(t *testing.T) {
	got := historySentence(historyEntryJSON{Kind: "mystery", Detail: []byte(`{"x":1}`)})
	if got != "mystery" {
		t.Errorf("sentence = %q", got)
	}
}

func TestTicketHistoryResultSchemaValidatesResults(t *testing.T) {
	validator := openRPCResultValidator(t, rpcDiscover(t), "ticket.history")
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	id := historyTicket(t, dataDir, repo, true)
	if err := validator.Validate(rpcDocument(t, dataDir, repo, "ticket.history", fmt.Sprint(id))); err != nil {
		t.Fatalf("history does not satisfy its schema: %v", err)
	}
}
