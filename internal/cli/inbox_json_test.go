package cli

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alcubie/delegator/internal/inbox"
	"github.com/alcubie/delegator/internal/store"
	"github.com/alcubie/delegator/internal/testfix"
)

// jsonGroups is every group that RPC inbox result writes, in the order that the text
// form of the inbox gives them.
var jsonGroups = []string{"done", "ready", "running", "failed", "queued"}

// jsonInboxFields is every key that one ticket of RPC inbox result holds.
var jsonInboxFields = []string{
	"id", "title", "status", "project", "depends_on", "all_depends_on", "blocks", "runs",
	"created", "accepted", "started", "merges_cleanly", "landed",
}

// inboxOnlyFields is every key of an inbox row that the show result lacks.
var inboxOnlyFields = []string{"depends_on", "all_depends_on", "blocks", "runs", "started"}

// eachGroup creates one ticket per inbox group and returns the store,
// repository, and IDs keyed by group name.
func eachGroup(t *testing.T, dataDir string) (*store.Store, string, map[string]int64) {
	t.Helper()
	s, queued, repo := queuedTicket(t, dataDir)
	ids := map[string]int64{"queued": queued}
	for _, name := range []string{"done", "ready", "running", "failed"} {
		ids[name] = queuedIn(t, s, repo, "the "+name+" ticket")
	}

	finishIn(t, s, ids["ready"])
	finishIn(t, s, ids["done"])
	if err := s.ChangeStatus(ids["done"], store.Done); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(ids["running"], "delegator/running", testAgentID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(ids["failed"], "delegator/failed", testAgentID); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeStatus(ids["failed"], store.Failed); err != nil {
		t.Fatal(err)
	}
	return s, repo, ids
}

// readInboxJSON reads the inbox document through dg rpc.
func readInboxJSON(t *testing.T, dataDir, workDir string, args ...string) map[string]any {
	t.Helper()
	return rpcDocument(t, dataDir, workDir, "inbox", args...)
}

// jsonGroup returns the tickets of one group of the document.
func jsonGroup(t *testing.T, got map[string]any, name string) []map[string]any {
	t.Helper()
	held, there := got[name]
	if !there {
		t.Fatalf("RPC inbox result holds no group %q: %v", name, got)
	}
	list, ok := held.([]any)
	if !ok {
		t.Fatalf("the group %q is %v, want a list", name, held)
	}
	tickets := make([]map[string]any, 0, len(list))
	for _, item := range list {
		ticket, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("the group %q holds %v, want a ticket", name, item)
		}
		tickets = append(tickets, ticket)
	}
	return tickets
}

// jsonGroupIDs returns the id of each ticket of one group, in the order that
// the document gives them.
func jsonGroupIDs(t *testing.T, got map[string]any, name string) []int64 {
	t.Helper()
	var ids []int64
	for _, ticket := range jsonGroup(t, got, name) {
		id, ok := ticket["id"].(float64)
		if !ok {
			t.Fatalf("a ticket of %q has the id %v, want a number", name, ticket["id"])
		}
		ids = append(ids, int64(id))
	}
	return ids
}

// ticketIDs returns the id of each ticket of one group of an inbox.Inbox, so a
// test compares the document with the structure it comes from.
func ticketIDs(tickets []store.OpenTicket) []int64 {
	var ids []int64
	for _, ticket := range tickets {
		ids = append(ids, ticket.ID)
	}
	return ids
}

// RPC supplies structured inbox data for external clients.
func TestRunJSONHoldsTheQueueAndEachGroup(t *testing.T) {
	dataDir := t.TempDir()
	_, repo, ids := eachGroup(t, dataDir)

	got := readInboxJSON(t, dataDir, repo)

	keys := slices.Sorted(maps.Keys(got))
	want := slices.Sorted(slices.Values(append([]string{"queue", "done_hours"}, jsonGroups...)))
	if !slices.Equal(keys, want) {
		t.Errorf("RPC inbox result holds the keys %v, want %v", keys, want)
	}
	for _, name := range jsonGroups {
		if held := jsonGroupIDs(t, got, name); !slices.Equal(held, []int64{ids[name]}) {
			t.Errorf("the group %q holds %v, want [%d]", name, held, ids[name])
		}
	}
}

func TestRunJSONGivesTheDefaultDoneWindowWhenDoneIsEmpty(t *testing.T) {
	dataDir := t.TempDir()
	_, _, repo := queuedTicket(t, dataDir)

	got := readInboxJSON(t, dataDir, repo)

	if got["done_hours"] != float64(24) {
		t.Errorf("done_hours = %v, want 24", got["done_hours"])
	}
	if tickets := jsonGroup(t, got, "done"); len(tickets) != 0 {
		t.Errorf("done = %v, want no ticket", tickets)
	}
}

func TestRunJSONDoneWindowAgreesWithDoneFiltering(t *testing.T) {
	for _, test := range []struct {
		name      string
		doneHours int
		age       time.Duration
		wantDone  bool
	}{
		{"custom window includes recent acceptance", 6, 5 * time.Hour, true},
		{"custom window excludes old acceptance", 6, 7 * time.Hour, false},
		{"zero excludes recent acceptance", 0, 0, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			dataDir := t.TempDir()
			s, _, repo := queuedTicket(t, dataDir)
			id := queuedIn(t, s, repo, "accepted ticket")
			finishIn(t, s, id)
			if err := s.ChangeStatus(id, store.Done); err != nil {
				t.Fatal(err)
			}
			if test.age > 0 {
				testfix.AgeAcceptance(t, dataDir, id, test.age)
			}
			if err := s.SetSetting("done_hours", fmt.Sprint(test.doneHours)); err != nil {
				t.Fatal(err)
			}

			got := readInboxJSON(t, dataDir, repo)

			if got["done_hours"] != float64(test.doneHours) {
				t.Errorf("done_hours = %v, want %d", got["done_hours"], test.doneHours)
			}
			ids := jsonGroupIDs(t, got, "done")
			if test.wantDone && !slices.Equal(ids, []int64{id}) {
				t.Errorf("done = %v, want [%d]", ids, id)
			}
			if !test.wantDone && len(ids) != 0 {
				t.Errorf("done = %v, want no ticket", ids)
			}
		})
	}
}

func TestRunJSONSaysWhetherTheQueueIsRunning(t *testing.T) {
	dataDir := t.TempDir()
	_, _, repo := queuedTicket(t, dataDir)

	if got := readInboxJSON(t, dataDir, repo); got["queue"] != "running" {
		t.Errorf("queue = %v, want running", got["queue"])
	}
	if _, err := runIn(t, dataDir, repo, "pause"); err != nil {
		t.Fatal(err)
	}
	if got := readInboxJSON(t, dataDir, repo); got["queue"] != "paused" {
		t.Errorf("queue = %v after dg pause, want paused", got["queue"])
	}
}

func TestRunJSONGivesAnEmptyListForAGroupWithNoTicket(t *testing.T) {
	dataDir := t.TempDir()
	_, _, repo := queuedTicket(t, dataDir)

	got := readInboxJSON(t, dataDir, repo)

	for _, name := range []string{"done", "ready", "running", "failed"} {
		if tickets := jsonGroup(t, got, name); len(tickets) != 0 {
			t.Errorf("the group %q holds %v, want no ticket", name, tickets)
		}
	}
}

// JSON ordering must match inbox.Get, including user-set positions that
// differ from ID order.
func TestRunJSONGivesEachGroupInTheOrderOfTheInbox(t *testing.T) {
	dataDir := t.TempDir()
	s, repo, ids := eachGroup(t, dataDir)
	for _, title := range []string{"the second queued", "the third queued"} {
		queuedIn(t, s, repo, title)
	}
	if _, err := runIn(t, dataDir, repo, "move", fmt.Sprint(ids["queued"]), "bottom"); err != nil {
		t.Fatal(err)
	}

	box, err := inbox.Get(s, time.Now().Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if want := ticketIDs(box.Queued); slices.IsSorted(want) {
		t.Fatalf("the queue is %v, want an order that the ids alone do not give", want)
	}

	got := readInboxJSON(t, dataDir, repo)

	for name, tickets := range map[string][]store.OpenTicket{
		"done": box.Done, "ready": box.Ready, "running": box.Running,
		"failed": box.Failed, "queued": box.Queued,
	} {
		want := ticketIDs(tickets)
		if held := jsonGroupIDs(t, got, name); !slices.Equal(held, want) {
			t.Errorf("the group %q holds %v, want %v", name, held, want)
		}
	}
}

// one returns the single ticket of a group, for a test whose inbox holds one
// ticket in each.
func one(t *testing.T, got map[string]any, name string) map[string]any {
	t.Helper()
	tickets := jsonGroup(t, got, name)
	if len(tickets) != 1 {
		t.Fatalf("the group %q holds %v, want one ticket", name, tickets)
	}
	return tickets[0]
}

// jsonRow returns the ticket of one group that holds an id, so a test of a
// group with more than one ticket does not depend on their order.
func jsonRow(t *testing.T, got map[string]any, name string, id int64) map[string]any {
	t.Helper()
	for _, ticket := range jsonGroup(t, got, name) {
		if ticket["id"] == float64(id) {
			return ticket
		}
	}
	t.Fatalf("the group %q holds no ticket %d: %v", name, id, got[name])
	return nil
}

// wantRFC3339 reads one key as a time of RFC 3339.
func wantRFC3339(t *testing.T, ticket map[string]any, key string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, fmt.Sprint(ticket[key]))
	if err != nil {
		t.Fatalf("%s = %v, want a time of RFC 3339", key, ticket[key])
	}
	return at
}

// Expose timestamps rather than elapsed strings so clients can keep their own
// clocks updating.
func TestRunJSONHoldsEachFieldOfATicket(t *testing.T) {
	dataDir := t.TempDir()
	s, repo, ids := eachGroup(t, dataDir)
	ticket, err := s.Ticket(ids["ready"])
	if err != nil {
		t.Fatal(err)
	}

	got := one(t, readInboxJSON(t, dataDir, repo), "ready")

	keys := slices.Sorted(maps.Keys(got))
	if want := slices.Sorted(slices.Values(jsonInboxFields)); !slices.Equal(keys, want) {
		t.Errorf("a ticket of RPC inbox result holds the keys %v, want %v", keys, want)
	}
	if got["id"] != float64(ids["ready"]) {
		t.Errorf("id = %v, want %d", got["id"], ids["ready"])
	}
	for key, want := range map[string]any{
		"title":   ticket.Title,
		"status":  string(ticket.Status),
		"project": repo,
	} {
		if got[key] != want {
			t.Errorf("%s = %v, want %v", key, got[key], want)
		}
	}
}

func TestRunJSONGivesTheTimesOfATicket(t *testing.T) {
	dataDir := t.TempDir()
	s, repo, ids := eachGroup(t, dataDir)
	ticket, err := s.Ticket(ids["done"])
	if err != nil {
		t.Fatal(err)
	}
	got := readInboxJSON(t, dataDir, repo)

	done := one(t, got, "done")
	if at := wantRFC3339(t, done, "created"); !at.Equal(ticket.Created) {
		t.Errorf("created = %v, want %v", at, ticket.Created)
	}
	if at := wantRFC3339(t, done, "accepted"); !at.Equal(ticket.Accepted) {
		t.Errorf("accepted = %v, want %v", at, ticket.Accepted)
	}

	lastRun, err := s.Run(ids["running"])
	if err != nil {
		t.Fatal(err)
	}
	if at := wantRFC3339(t, one(t, got, "running"), "started"); !at.Equal(lastRun.StartedAt) {
		t.Errorf("started = %v, want %v", at, lastRun.StartedAt)
	}
}

// A card distinguishes a ticket that went back for changes from one awaiting
// a first review, so each row carries the number of runs it has had.
func TestRunJSONCountsTheRunsOfATicket(t *testing.T) {
	dataDir := t.TempDir()
	s, _, repo := queuedTicket(t, dataDir)
	reviewed := queuedIn(t, s, repo, "a ticket sent back for changes")
	finishIn(t, s, reviewed)
	// The inbox sweeps a running ticket whose supervisor died into FAILED,
	// so the rerun holds a PID that is alive.
	if _, err := s.Rerun(reviewed, testAgentID, os.Getpid()); err != nil {
		t.Fatal(err)
	}

	got := readInboxJSON(t, dataDir, repo)

	if runs := one(t, got, "running")["runs"]; runs != float64(2) {
		t.Errorf("runs = %v for a ticket that ran twice, want 2", runs)
	}
	if runs := one(t, got, "queued")["runs"]; runs != float64(0) {
		t.Errorf("runs = %v for a ticket that never ran, want 0", runs)
	}
}

func TestRunJSONGivesNullForATimeWithNoValue(t *testing.T) {
	dataDir := t.TempDir()
	_, _, repo := queuedTicket(t, dataDir)

	got := one(t, readInboxJSON(t, dataDir, repo), "queued")

	for _, key := range []string{"accepted", "started"} {
		if value, held := got[key]; !held || value != nil {
			t.Errorf("%s = %v for a ticket in the queue, want null", key, value)
		}
	}
	if got["created"] == nil {
		t.Error("created = null for a ticket in the queue, want the time it arrived")
	}
	for _, key := range []string{"depends_on", "all_depends_on", "blocks"} {
		if dependencies, ok := got[key].([]any); !ok || len(dependencies) != 0 {
			t.Errorf("%s = %#v for an unlinked ticket, want []", key, got[key])
		}
	}
}

// Match the terminal note: accepted prerequisites disappear, while cancelled
// prerequisites continue to block, and identifiers retain store order.
func TestRunJSONGivesTheUnfinishedDependenciesOfATicket(t *testing.T) {
	dataDir := t.TempDir()
	s, dependent, repo := queuedTicket(t, dataDir)
	first := queuedIn(t, s, repo, "first unfinished dependency")
	accepted := queuedIn(t, s, repo, "accepted dependency")
	cancelled := queuedIn(t, s, repo, "cancelled dependency")
	if err := s.AddDependencies(dependent, cancelled, accepted, first); err != nil {
		t.Fatal(err)
	}
	finishIn(t, s, accepted)
	if err := s.ChangeStatus(accepted, store.Done); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeStatus(cancelled, store.Cancelled); err != nil {
		t.Fatal(err)
	}

	var got map[string]any
	for _, ticket := range jsonGroup(t, readInboxJSON(t, dataDir, repo), "queued") {
		if ticket["id"] == float64(dependent) {
			got = ticket
			break
		}
	}
	if got == nil {
		t.Fatalf("queued result holds no ticket %d", dependent)
	}
	want := []any{float64(first), float64(cancelled)}
	if dependencies, ok := got["depends_on"].([]any); !ok || !slices.Equal(dependencies, want) {
		t.Errorf("depends_on = %#v, want %#v", got["depends_on"], want)
	}
}

// Keep absolute paths; shells do not expand a tilde obtained from a variable.
func TestRunJSONGivesTheFullPathOfTheProject(t *testing.T) {
	dataDir := t.TempDir()
	_, _, repo := queuedTicket(t, dataDir)
	// Place the repository under home to exercise abbreviation
	// boundaries.
	t.Setenv("HOME", filepath.Dir(repo))

	got := one(t, readInboxJSON(t, dataDir, repo), "queued")

	path, ok := got["project"].(string)
	if !ok {
		t.Fatalf("project = %v, want a path", got["project"])
	}
	if !filepath.IsAbs(path) || strings.Contains(path, "~") {
		t.Errorf("project = %q, want a full path with no tilde", path)
	}
}

// A client that draws its own rows marks the conflict from the field. Only a
// ready ticket holds a change waiting to be merged, so every other one gives
// no answer rather than a false one a client would mark.
func TestRunJSONReportsWhetherAReadyTicketMerges(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	conflicted := readyChangeIn(t, s, dataDir, repo, "the ticket the default branch overtook")
	clean := readyWorktreeIn(t, s, dataDir, repo, "the ticket that still merges")
	commitReadyFile(t, s, dataDir, clean, "another-file.txt")
	running := queuedIn(t, s, repo, "the ticket in work")
	if _, err := s.Claim(running, "delegator/running", testAgentID); err != nil {
		t.Fatal(err)
	}
	landConflictingChange(t, repo)

	got := readInboxJSON(t, dataDir, repo)

	for _, test := range []struct {
		group string
		id    int64
		want  any
	}{
		{"ready", conflicted, false},
		{"ready", clean, true},
		{"running", running, nil},
	} {
		answer := mergeAnswerOf(t, jsonRow(t, got, test.group, test.id))
		if answer != test.want {
			t.Errorf("merges_cleanly = %#v for ticket %d of %q, want %#v",
				answer, test.id, test.group, test.want)
		}
	}
}

func TestRunJSONReportsWhetherAReadyTicketLanded(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	landed := readyChangeIn(t, s, dataDir, repo, "the ticket that landed")
	waiting := readyWorktreeIn(t, s, dataDir, repo, "the ticket that waits")
	commitReadyFile(t, s, dataDir, waiting, "another-file.txt")
	running := queuedIn(t, s, repo, "the ticket in work")
	if _, err := s.Claim(running, "delegator/running", testAgentID); err != nil {
		t.Fatal(err)
	}
	testfix.CommitFileIn(t, repo, ticketWorkFile, "the ticket change\n", "squash merge")

	got := readInboxJSON(t, dataDir, repo)

	for _, test := range []struct {
		group string
		id    int64
		want  any
	}{
		{"ready", landed, true},
		{"ready", waiting, false},
		{"running", running, nil},
	} {
		row := jsonRow(t, got, test.group, test.id)
		answer, held := row["landed"]
		if !held || answer != test.want {
			t.Errorf("landed = %#v for ticket %d of %q, want %#v", answer, test.id, test.group, test.want)
		}
	}
}

// A project the person moved or removed leaves Git with no answer to give, and
// the inbox is the one place that must still show every ticket.
func TestRunJSONGivesNoMergeAnswerForAProjectThatIsGone(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	gone := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	here := readyChangeIn(t, s, dataDir, repo, "the ticket of the project that is here")
	lost := readyChangeIn(t, s, dataDir, gone, "the ticket of the project that is gone")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}

	got := readInboxJSON(t, dataDir, repo)

	if answer := mergeAnswerOf(t, jsonRow(t, got, "ready", lost)); answer != nil {
		t.Errorf("merges_cleanly = %#v for a project that is gone, want null", answer)
	}
	if answer := mergeAnswerOf(t, jsonRow(t, got, "ready", here)); answer != true {
		t.Errorf("merges_cleanly = %#v for the ticket of the project that is here, want true", answer)
	}
}

// ReadyMerges leaves out an archived project, the way the automatic check of
// Conflicting already does, so a ready ticket of one reports no answer rather
// than costing a Git process.
func TestRunJSONGivesNoMergeAnswerForAnArchivedProject(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := readyChangeIn(t, s, dataDir, repo, "the ticket of the archived project")
	landConflictingChange(t, repo)
	if _, err := runIn(t, dataDir, t.TempDir(), "project", "archive", projectPath(t, repo)); err != nil {
		t.Fatal(err)
	}

	got := readInboxJSON(t, dataDir, repo)

	if answer := mergeAnswerOf(t, jsonRow(t, got, "ready", id)); answer != nil {
		t.Errorf("merges_cleanly = %#v for a ready ticket of an archived project, want null", answer)
	}
}

// Shared fields must match the show result; the rest are inbox-specific.
func TestRunJSONNamesEachFieldAsShowDoes(t *testing.T) {
	dataDir := t.TempDir()
	_, repo, ids := eachGroup(t, dataDir)

	row := one(t, readInboxJSON(t, dataDir, repo), "done")
	shown := showJSON(t, dataDir, repo, fmt.Sprint(ids["done"]))

	for key, want := range row {
		if slices.Contains(inboxOnlyFields, key) {
			continue
		}
		got, there := shown[key]
		if !there {
			t.Errorf("RPC inbox result holds the key %q and RPC show result holds %v", key, slices.Sorted(maps.Keys(shown)))
			continue
		}
		if got != want {
			t.Errorf("%s is %v in the inbox and %v in dg show", key, want, got)
		}
	}
}

// Color flags must not inject terminal escapes into structured results.
func TestRunJSONTakesNoColour(t *testing.T) {
	dataDir := t.TempDir()
	_, repo, _ := eachGroup(t, dataDir)

	plain, err := rpcIn(t, dataDir, repo, `{"jsonrpc":"2.0","method":"inbox","id":1}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"always", "never", "auto"} {
		request := fmt.Sprintf(`{"jsonrpc":"2.0","method":"inbox","params":{"color":%q},"id":1}`, mode)
		got, err := rpcIn(t, dataDir, repo, request)
		if err != nil {
			t.Fatal(err)
		}
		if got != plain {
			t.Errorf("RPC inbox result --color=%s wrote\n%s\nwant\n%s", mode, got, plain)
		}
	}
	if strings.Contains(plain, "\x1b") {
		t.Errorf("RPC inbox result is coloured:\n%q", plain)
	}
}

// Keep <, >, and & readable; this JSON is not embedded in HTML.
func TestRunJSONKeepsTheCharactersOfTheTitle(t *testing.T) {
	dataDir := t.TempDir()
	s, _, repo := queuedTicket(t, dataDir)
	const title = "Take <staging> out of the DNS & the load balancer"
	queuedIn(t, s, repo, title)

	out, err := rpcIn(t, dataDir, repo, `{"jsonrpc":"2.0","method":"inbox","id":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, title) {
		t.Errorf("RPC inbox result does not hold the title as it is:\n%s", out)
	}
}

func TestInboxJSONIncludesCompletedAndHiddenRelationships(t *testing.T) {
	dataDir := t.TempDir()
	s, dependent, repo := queuedTicket(t, dataDir)
	first := queuedIn(t, s, repo, "first prerequisite")
	completed := queuedIn(t, s, repo, "completed prerequisite")
	hidden := queuedIn(t, s, repo, "cancelled dependent")
	if err := s.AddDependencies(dependent, completed, first); err != nil {
		t.Fatal(err)
	}
	if err := s.AddDependencies(hidden, completed); err != nil {
		t.Fatal(err)
	}
	finishIn(t, s, completed)
	if err := s.ChangeStatus(completed, store.Done); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeStatus(hidden, store.Cancelled); err != nil {
		t.Fatal(err)
	}
	// An accepted prerequisite remains linked even when the done window excludes it.
	open, err := s.OpenTickets()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range open {
		if row.ID == dependent && !slices.Equal(row.AllDependsOn, []int64{first, completed}) {
			t.Errorf("open prerequisites = %v", row.AllDependsOn)
		}
	}
	result := readInboxJSON(t, dataDir, repo)
	done := one(t, result, "done")
	if got, ok := done["blocks"].([]any); !ok || !slices.Equal(got, []any{float64(dependent), float64(hidden)}) {
		t.Errorf("done blocks = %#v", done["blocks"])
	}
	for _, row := range jsonGroup(t, result, "queued") {
		if row["id"] != float64(dependent) {
			continue
		}
		wantByKey := map[string][]any{
			"depends_on":     {float64(first)},
			"all_depends_on": {float64(first), float64(completed)},
		}
		for key, want := range wantByKey {
			if got, ok := row[key].([]any); !ok || !slices.Equal(got, want) {
				t.Errorf("%s = %#v, want %#v", key, row[key], want)
			}
		}
	}
}
