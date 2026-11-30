package cli

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/alcubie/delegator/internal/project"
	"github.com/alcubie/delegator/internal/run"
	"github.com/alcubie/delegator/internal/store"
	"github.com/alcubie/delegator/internal/testfix"
)

// queuedIn creates a queued ticket, registering repo on its first use.
func queuedIn(t *testing.T, s *store.Store, repo, title string) int64 {
	t.Helper()
	projectID, err := s.ProjectID(repo, repoBranch)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.AddTicket(projectID, title)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// finishIn moves a queued ticket through a run to Ready and returns its
// branch. The ticket reports no commit.
func finishIn(t *testing.T, s *store.Store, id int64) string {
	t.Helper()
	return finishWith(t, s, id, false)
}

// finishAtTipIn is finishIn for a ticket that reports the tip of its branch.
func finishAtTipIn(t *testing.T, s *store.Store, id int64) string {
	t.Helper()
	return finishWith(t, s, id, true)
}

func finishWith(t *testing.T, s *store.Store, id int64, reportTip bool) string {
	t.Helper()
	branch := fmt.Sprintf("delegator/%d-a-title", id)
	ticket, err := s.Ticket(id)
	if err != nil {
		t.Fatal(err)
	}
	testfix.GitIn(t, ticket.Project.Path, "branch", branch)
	if _, err := s.Claim(id, branch, testAgentID); err != nil {
		t.Fatal(err)
	}
	commit := ""
	if reportTip {
		commit = testfix.GitOut(t, ticket.Project.Path, "rev-parse", branch)
	}
	if err := s.FinishTicket(id, commit, "", ""); err != nil {
		t.Fatal(err)
	}
	return branch
}

// assertReadyOrder verifies the fixture's ready positions in head-first order.
func assertReadyOrder(t *testing.T, s *store.Store, ids ...int64) {
	t.Helper()
	tickets, err := s.OpenTickets()
	if err != nil {
		t.Fatal(err)
	}
	positions := make(map[int64]int, len(tickets))
	for _, ticket := range tickets {
		if ticket.Status == store.Ready {
			positions[ticket.ID] = ticket.Position
		}
	}
	for position, id := range ids {
		if got := positions[id]; got != position+1 {
			t.Errorf("ticket %d ready position = %d, want %d", id, got, position+1)
		}
	}
}

// showJSON reads the show document through dg rpc.
func showJSON(t *testing.T, dataDir, workDir string, args ...string) map[string]any {
	t.Helper()
	return rpcDocument(t, dataDir, workDir, "show", args...)
}

// actionIn reads one entry of the actions object of the show result, named by
// the operation of its command.
func actionIn(t *testing.T, dataDir, workDir string, id int64, operation string) map[string]any {
	t.Helper()
	got := showJSON(t, dataDir, workDir, fmt.Sprint(id))
	actions, held := got["actions"].(map[string]any)
	if !held {
		t.Fatalf("show result holds no actions: %#v", got)
	}
	action, held := actions[operation].(map[string]any)
	if !held {
		t.Fatalf("actions holds no %s: %#v", operation, actions)
	}
	return action
}

// assertAvailable fails unless the entry of one command reports that the state
// of the ticket lets it run.
func assertAvailable(t *testing.T, dataDir, workDir string, id int64, operation string) {
	t.Helper()
	action := actionIn(t, dataDir, workDir, id, operation)
	if action["applicable"] != true {
		t.Errorf("actions.%s.applicable = %#v, want true beside an available command",
			operation, action["applicable"])
	}
	if action["available"] != true {
		t.Errorf("actions.%s.available = %#v, want true", operation, action["available"])
	}
	if action["reason"] != nil {
		t.Errorf("actions.%s.reason = %#v, want null", operation, action["reason"])
	}
}

// refusalIn reads the reason that the entry of one command holds, and fails
// unless the entry refuses the ticket.
func refusalIn(t *testing.T, dataDir, workDir string, id int64, operation string) string {
	t.Helper()
	action := actionIn(t, dataDir, workDir, id, operation)
	if action["available"] != false {
		t.Errorf("actions.%s.available = %#v, want false", operation, action["available"])
	}
	reason, ok := action["reason"].(string)
	if !ok {
		t.Fatalf("actions.%s.reason = %#v, want a reason", operation, action["reason"])
	}
	return reason
}

// acceptErrorIn runs dg accept and returns the message it refuses with.
func acceptErrorIn(t *testing.T, dataDir, workDir string, id int64) string {
	t.Helper()
	if _, err := runIn(t, dataDir, workDir, "accept", fmt.Sprint(id)); err != nil {
		return err.Error()
	}
	t.Fatalf("dg accept closed ticket %d", id)
	return ""
}

// cancelErrorIn runs dg cancel and returns the message it refuses with.
func cancelErrorIn(t *testing.T, dataDir, workDir string, id int64) string {
	t.Helper()
	if _, err := runIn(t, dataDir, workDir, "cancel", fmt.Sprint(id)); err != nil {
		return err.Error()
	}
	t.Fatalf("dg cancel closed ticket %d", id)
	return ""
}

// editErrorIn runs dg edit and returns the message it refuses with.
func editErrorIn(t *testing.T, dataDir, workDir string, id int64) string {
	t.Helper()
	if _, err := editIn(t, dataDir, workDir, id, "--title", "A changed title"); err != nil {
		return err.Error()
	}
	t.Fatalf("dg edit changed ticket %d", id)
	return ""
}

// withoutGit empties the PATH, so a command that starts git fails and one that
// answers from the store and the directory alone does not.
func withoutGit(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
}

// closedTicket builds a ticket and moves it to a closed status, leaving the
// worktree and the run that the command closing it would take away.
func closedTicket(t *testing.T, dataDir string, status store.TicketStatus) (id int64, repo string) {
	t.Helper()
	s, id, repo := readyTicket(t, dataDir)
	if err := s.ChangeStatus(id, status); err != nil {
		t.Fatal(err)
	}
	return id, repo
}

// ticketWithStatus builds a ticket in one status, so that a test of a rule
// that reads the status alone can walk every one of them.
func ticketWithStatus(t *testing.T, dataDir string, status store.TicketStatus) (id int64, repo string) {
	t.Helper()
	switch status {
	case store.Queued:
		_, id, repo := queuedTicket(t, dataDir)
		return id, repo
	case store.Running:
		_, id, repo, _ := runningTicket(t, dataDir)
		return id, repo
	case store.Ready:
		_, id, repo := readyTicket(t, dataDir)
		return id, repo
	case store.Failed:
		_, id, repo := failedTicket(t, dataDir)
		return id, repo
	case store.Done, store.Cancelled:
		return closedTicket(t, dataDir, status)
	}
	t.Fatalf("no fixture builds a %s ticket", status)
	return 0, ""
}

// everyStatus is the statuses a ticket can hold, for a test of a rule that
// must answer for all of them.
var everyStatus = []store.TicketStatus{
	store.Queued, store.Running, store.Ready, store.Failed, store.Done, store.Cancelled,
}

// restartErrorIn runs dg restart and returns the message it refuses with.
func restartErrorIn(t *testing.T, dataDir, workDir string, id int64) string {
	t.Helper()
	if _, err := runIn(t, dataDir, workDir, "restart", fmt.Sprint(id)); err != nil {
		return err.Error()
	}
	t.Fatalf("dg restart started ticket %d", id)
	return ""
}

// jsonFields is every key that RPC show result writes, in the order that the
// text form gives the fields.
var jsonFields = []string{
	"id", "title", "status", "project", "ticket", "worktree",
	"branch", "session", "commit", "base", "created", "accepted", "prose",
	"depends_on", "blocks", "merges_cleanly", "landed", "actions",
}

// mergeAnswerIn reads the merge answer of the show result, which is a boolean
// or null.
func mergeAnswerIn(t *testing.T, dataDir, workDir string, id int64) any {
	t.Helper()
	return mergeAnswerOf(t, showJSON(t, dataDir, workDir, fmt.Sprint(id)))
}

// mergeAnswerOf reads the merge answer of a result or of one row of a result,
// which is a boolean or null.
func mergeAnswerOf(t *testing.T, got map[string]any) any {
	t.Helper()
	answer, held := got["merges_cleanly"]
	if !held {
		t.Fatalf("the result holds no merges_cleanly: %#v", got)
	}
	return answer
}

func TestWrapBreaksAtASpace(t *testing.T) {
	got := wrap("the quick brown fox jumps over the lazy dog", 20)
	want := []string{"the quick brown fox", "jumps over the lazy", "dog"}
	if !slices.Equal(got, want) {
		t.Errorf("wrap = %q, want %q", got, want)
	}
}

func TestWrapWithAWordLongerThanTheWidth(t *testing.T) {
	// Unbreakable paths may exceed the wrap width.
	got := wrap("a supercalifragilistic word", 10)
	want := []string{"a", "supercalifragilistic", "word"}
	if !slices.Equal(got, want) {
		t.Errorf("wrap = %q, want %q", got, want)
	}
}

func TestWrapWithNoText(t *testing.T) {
	if got := wrap("", 20); len(got) != 0 {
		t.Errorf("wrap = %q, want nothing", got)
	}
}

func TestWrapKeepsEachEmptyLineOfTheProse(t *testing.T) {
	got := wrap("one\n\ntwo", 20)
	want := []string{"one", "", "two"}
	if !slices.Equal(got, want) {
		t.Errorf("wrap = %q, want %q", got, want)
	}
}

func TestAgo(t *testing.T) {
	tests := []struct {
		when time.Time
		want string
	}{
		{time.Date(2026, 8, 28, 11, 59, 30, 0, time.UTC), "just now"},
		{time.Date(2026, 8, 28, 11, 58, 0, 0, time.UTC), "2m ago"},
		{time.Date(2026, 8, 28, 10, 0, 0, 0, time.UTC), "2h ago"},
		{time.Date(2026, 8, 26, 12, 0, 0, 0, time.UTC), "2d ago"},
		{time.Time{}, ""},
	}
	for _, test := range tests {
		if got := ago(test.when, testNow); got != test.want {
			t.Errorf("ago(%v) = %q, want %q", test.when, got, test.want)
		}
	}
}

func TestAgoInTheFuture(t *testing.T) {
	if got := ago(testNow.Add(time.Hour), testNow); got != "just now" {
		t.Errorf("ago = %q, want %q", got, "just now")
	}
}

func TestTilde(t *testing.T) {
	tests := []struct {
		path, home, want string
	}{
		{"/home/person/.local/share/delegator/tickets/4.md", "/home/person",
			"~/.local/share/delegator/tickets/4.md"},
		{"/home/person", "/home/person", "~"},
		{"/projects/one", "/home/person", "/projects/one"},
		// a directory whose name starts with the home is not below it
		{"/home/person2/work", "/home/person", "/home/person2/work"},
		// no home means no change
		{"/home/person/work", "", "/home/person/work"},
	}
	for _, test := range tests {
		if got := tilde(test.path, test.home); got != test.want {
			t.Errorf("tilde(%q, %q) = %q, want %q", test.path, test.home, got, test.want)
		}
	}
}

// showTicketLines renders at testNow with an existing worktree. A zero
// started value represents a never-run ticket.
func showTicketLines(t *testing.T, ticket store.Ticket, prose string, started time.Time) []string {
	t.Helper()
	var out bytes.Buffer
	writeTicket(&out, shown{
		Ticket:    ticket,
		ProseFile: proseFile("/data", ticket.ID),
		Prose:     prose,
		Worktree:  run.WorktreePath("/data", ticket.ID),
		Started:   started,
	}, testNow)
	return strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
}

// timeOf extracts the timestamp line between heading and rule, or empty when
// absent.
func timeOf(t *testing.T, lines []string) string {
	t.Helper()
	line := strings.TrimSpace(lines[1])
	if strings.HasPrefix(line, "─") {
		return ""
	}
	return line
}

func TestWriteTicketHoldsEachPart(t *testing.T) {
	ticket := store.Ticket{
		ID:      4,
		Project: store.Project{Path: "/projects/web-api"},
		Title:   "Remove the staging app",
		Status:  store.Ready,
		Branch:  "delegator/4-remove-the-staging-app",
		Session: "e55e382e-2c88-4de7-a31d-ab8763a0fb5a",
		Changed: time.Date(2026, 8, 28, 10, 0, 0, 0, time.UTC),
	}
	out := strings.Join(showTicketLines(t, ticket, "Remove the staging app and the volume.", time.Time{}), "\n")

	for _, want := range []string{
		"#4", "Remove the staging app", "ready", "2h ago",
		"ticket", "/data/tickets/4.md",
		"worktree", "/data/worktrees/4",
		"project", "/projects/web-api",
		"branch", "delegator/4-remove-the-staging-app",
		"session", "e55e382e-2c88-4de7-a31d-ab8763a0fb5a",
		"Remove the staging app and the volume.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the ticket does not hold %q:\n%s", want, out)
		}
	}
}

// Omit empty dependency rows as with other missing fields.
func TestWriteTicketWithNoLinkWritesNoRow(t *testing.T) {
	var out bytes.Buffer
	writeTicket(&out, shown{Ticket: store.Ticket{
		ID:      4,
		Project: store.Project{Path: "/projects/web-api"},
		Title:   "Remove the staging app",
		Status:  store.Queued,
	}, ProseFile: proseFile("/data", 4)}, testNow)

	if strings.Contains(out.String(), "depends") || strings.Contains(out.String(), "blocks") {
		t.Errorf("dg show holds a row of links for a ticket that has none:\n%s", out.String())
	}
}

// A ticket can both wait on earlier work and let later work go. Both relations
// name every linked ticket, and blocks follows depends on in the display.
func TestWriteTicketNamesWhatItBlocks(t *testing.T) {
	var out bytes.Buffer
	writeTicket(&out, shown{Ticket: store.Ticket{
		ID:      4,
		Project: store.Project{Path: "/projects/web-api"},
		Title:   "Remove the staging app",
		Status:  store.Queued,
	}, ProseFile: proseFile("/data", 4), DependsOn: []int64{1, 2}, Blocks: []int64{5, 6}}, testNow)

	text := out.String()
	depends := strings.Index(text, "depends on  #1 #2")
	blocks := strings.Index(text, "blocks      #5 #6")
	if depends < 0 || blocks < 0 || blocks < depends {
		t.Errorf("dg show links = %q, want depends on followed by blocks", text)
	}
}

// Show completed dependencies too, preserving the full relationship record.
func TestRunShowNamesEveryLinkIncludingADoneOne(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	first := queuedIn(t, s, repo, "the work it builds on")
	second := queuedIn(t, s, repo, "the other work")
	finishIn(t, s, first)
	if err := s.ChangeStatus(first, store.Done); err != nil {
		t.Fatal(err)
	}

	out, err := runIn(t, dataDir, repo, "ticket", "create",
		"--after", fmt.Sprint(first), "--after", fmt.Sprint(second), "Remove the last of it", "--no-body")
	if err != nil {
		t.Fatal(err)
	}
	out, err = runIn(t, dataDir, repo, "show", fmt.Sprint(idOf(t, out)))
	if err != nil {
		t.Fatal(err)
	}

	if want := fmt.Sprintf("depends on  #%d #%d", first, second); !strings.Contains(out, want) {
		t.Errorf("dg show does not hold %q:\n%s", want, out)
	}
}

// Exercise stored run timestamps through dg show, allowing a few seconds of
// elapsed test time.
func TestRunShowGivesTheDurationOfTheRun(t *testing.T) {
	dataDir := t.TempDir()
	_, id, repo, _ := runningTicket(t, dataDir)

	out, err := runIn(t, dataDir, repo, "show", strconv.FormatInt(id, 10))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out, "\n")
	if !strings.HasSuffix(lines[0], string(store.Running)) {
		t.Errorf("the heading does not end with the status: %q", lines[0])
	}
	if !regexp.MustCompile(`^ +00:00:0\d$`).MatchString(lines[1]) {
		t.Errorf("the line below the heading holds no duration of the run: %q", lines[1])
	}
}

// Failed tickets show their failure timestamp beside the status.
func TestRunShowOnAFailedTicketSaysFailedAndGivesTheTime(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := queuedIn(t, s, repo, "the ticket that failed")
	if _, err := s.Claim(id, fmt.Sprintf("delegator/%d-a-title", id), testAgentID); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeStatus(id, store.Failed); err != nil {
		t.Fatal(err)
	}

	out, err := runIn(t, dataDir, repo, "show", fmt.Sprint(id))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out, "\n")
	if !strings.HasSuffix(lines[0], "failed") {
		t.Errorf("the heading does not end with the status: %q", lines[0])
	}
	if !regexp.MustCompile(`^ +(just now|\d+[mhd] ago)$`).MatchString(lines[1]) {
		t.Errorf("the line below the heading holds no time of the failure: %q", lines[1])
	}
}

func TestRunShowReadsTheRowAndTheFile(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	const title = "Remove the staging app"
	const body = "Remove the app, the volume and the records of the DNS."
	if _, err := runIn(t, dataDir, repo, "ticket", "create", title, body); err != nil {
		t.Fatal(err)
	}

	out, err := runIn(t, dataDir, repo, "show", "1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"#1", title, "queued", body, "ticket"} {
		if !strings.Contains(out, want) {
			t.Errorf("dg show does not hold %q:\n%s", want, out)
		}
	}
}

func TestRunShowGivesTheAgentOfTheLastRun(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := queuedIn(t, s, repo, "Record the agent")
	agentID, err := s.AgentID("claude")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(id, "delegator/1-record-the-agent", agentID); err != nil {
		t.Fatal(err)
	}

	out, err := runIn(t, dataDir, repo, "show", fmt.Sprint(id))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "agent       claude") {
		t.Errorf("dg show does not hold the agent of the run:\n%s", out)
	}
}

func TestRunShowWithNoRunGivesNoAgent(t *testing.T) {
	dataDir := t.TempDir()
	_, id, repo := queuedTicket(t, dataDir)

	out, err := runIn(t, dataDir, repo, "show", fmt.Sprint(id))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "agent") {
		t.Errorf("dg show holds an agent for a ticket with no run:\n%s", out)
	}
}

func TestRunShowGivesTheWorktreeUntilAcceptTakesItAway(t *testing.T) {
	dataDir := t.TempDir()
	_, id, repo := readyTicket(t, dataDir)

	out, err := runIn(t, dataDir, repo, "show", fmt.Sprint(id))
	if err != nil {
		t.Fatal(err)
	}
	if want := run.WorktreePath(dataDir, id); !strings.Contains(out, want) {
		t.Errorf("dg show does not hold the worktree %q:\n%s", want, out)
	}

	if _, err := runIn(t, dataDir, repo, "accept", fmt.Sprint(id)); err != nil {
		t.Fatal(err)
	}
	out, err = runIn(t, dataDir, repo, "show", fmt.Sprint(id))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "worktree") {
		t.Errorf("dg show holds a worktree that dg accept removed:\n%s", out)
	}
}

func TestRunShowWithATicketThatIsNotThere(t *testing.T) {
	out, err := runIn(t, t.TempDir(), testfix.Repo(t, repoBranch), "show", "9999")
	if !errors.Is(err, store.ErrNoTicket) {
		t.Fatalf("err = %v, want ErrNoTicket", err)
	}
	if out != "" {
		t.Errorf("dg show wrote %q, want nothing", out)
	}
}

func TestRunShowWithAnIDThatIsNotANumber(t *testing.T) {
	_, err := runIn(t, t.TempDir(), testfix.Repo(t, repoBranch), "show", "banana")
	if err == nil {
		t.Fatal("dg show took an id that is not a number")
	}
	if !strings.Contains(err.Error(), "banana") {
		t.Errorf("err = %v, and it does not name what the person wrote", err)
	}
}

// Preserve Markdown line breaks, including lists and long lines.
func TestWriteTicketKeepsTheProseAsItIs(t *testing.T) {
	prose := "A line that is quite long and holds more than the width of the wrap for the flags.\n" +
		"\n" +
		"1. The first item of a list that is also long enough to go past the width.\n" +
		"2. The second item.\n"
	ticket := store.Ticket{ID: 4, Project: store.Project{Path: "/p/one"}, Title: "a title", Status: store.Queued}

	got := showTicketLines(t, ticket, prose, time.Time{})
	for _, want := range []string{
		"  A line that is quite long and holds more than the width of the wrap for the flags.",
		"  1. The first item of a list that is also long enough to go past the width.",
		"  2. The second item.",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("the prose does not hold the line %q:\n%s", want, strings.Join(got, "\n"))
		}
	}
	for _, line := range got {
		if strings.HasSuffix(line, " ") {
			t.Errorf("a line ends with a space: %q", line)
		}
	}
}

// Use the latest transition for status age; running tickets instead use
// elapsed run time.
func TestWriteTicketShowsTheTimeOfTheLastChange(t *testing.T) {
	base := store.Ticket{
		ID: 4, Project: store.Project{Path: "/p/one"}, Title: "a title",
		Changed: time.Date(2026, 8, 28, 10, 0, 0, 0, time.UTC),
	}
	for _, test := range []struct {
		status store.TicketStatus
		want   string
	}{
		{store.Ready, "2h ago"},
		{store.Queued, "2h ago"},
		{store.Failed, "2h ago"},
		{store.Done, "2h ago"},
		{store.Cancelled, "2h ago"},
		{store.Running, ""},
	} {
		ticket := base
		ticket.Status = test.status
		lines := showTicketLines(t, ticket, "", time.Time{})
		if got := timeOf(t, lines); got != test.want {
			t.Errorf("a %s ticket has the time %q, want %q", test.status, got, test.want)
		}
		if !strings.Contains(lines[0], string(test.status)) {
			t.Errorf("the heading does not hold the status: %q", lines[0])
		}
	}
}

// Keep the time on a separate line aligned under status, leaving room for
// long titles.
func TestWriteTicketPutsTheTimeBelowTheStatus(t *testing.T) {
	ticket := store.Ticket{
		ID: 4, Project: store.Project{Path: "/p/one"},
		Title:   "a title that is long enough to have crowded the time",
		Status:  store.Ready,
		Changed: testNow.Add(-2 * time.Hour),
	}

	lines := showTicketLines(t, ticket, "", time.Time{})
	if got := utf8.RuneCountInString(lines[0]); got > ruleWidth {
		t.Errorf("the heading is %d characters wide, want %d at most: %q", got, ruleWidth, lines[0])
	}
	if !strings.HasSuffix(lines[0], string(store.Ready)) {
		t.Errorf("the heading does not end with the status: %q", lines[0])
	}
	if want := strings.Repeat(" ", ruleWidth-len("2h ago")) + "2h ago"; lines[1] != want {
		t.Errorf("the line of the time is %q, want %q", lines[1], want)
	}
	if !strings.HasPrefix(strings.TrimSpace(lines[2]), "─") {
		t.Errorf("the rule does not come below the time: %q", lines[2])
	}
}

// Never show a ticking duration for a run that has ended.
func TestWriteTicketShowsNoDurationWhenTheTicketIsNotRunning(t *testing.T) {
	base := store.Ticket{
		ID: 9, Project: store.Project{Path: "/p/one"}, Title: "a title",
		Changed: testNow.Add(-2 * time.Hour),
	}
	started := testNow.Add(-(14*time.Minute + 7*time.Second))

	for _, status := range []store.TicketStatus{store.Ready, store.Queued, store.Failed} {
		ticket := base
		ticket.Status = status
		if got := timeOf(t, showTicketLines(t, ticket, "", started)); got == "00:14:07" {
			t.Errorf("a %s ticket gives the duration of a run: %q", status, got)
		}
	}
}

// Wrap metadata to the rule width while preserving description line breaks.
func TestWriteTicketKeepsEachFieldInsideTheRule(t *testing.T) {
	ticket := store.Ticket{
		ID: 4, Project: store.Project{Path: "/projects/a-name-of-some-length"}, Title: "a title", Status: store.Ready,
		Branch:  "delegator/4-a-title",
		Session: "e55e382e-2c88-4de7-a31d-ab8763a0fb5a",
	}
	for _, line := range showTicketLines(t, ticket, "", time.Time{}) {
		if n := len([]rune(line)); n > ruleWidth {
			t.Errorf("the line takes %d columns and the rule takes %d: %q", n, ruleWidth, line)
		}
	}
}

// showCommit returns the commit row of dg show for a ticket whose commit is the
// head of repo.
func showCommit(t *testing.T, repo, hash string) string {
	t.Helper()
	var out bytes.Buffer
	writeTicket(&out, shown{Ticket: store.Ticket{
		ID:      4,
		Project: store.Project{Path: repo},
		Title:   "a title",
		Status:  store.Ready,
		Commit:  hash,
	}, ProseFile: proseFile(t.TempDir(), 4)}, time.Now())

	for line := range strings.SplitSeq(out.String(), "\n") {
		if strings.Contains(line, "commit") {
			return line
		}
	}
	return ""
}

func TestWriteTicketGivesTheShortHashAndTheSubject(t *testing.T) {
	repo := testfix.Repo(t, repoBranch)
	testfix.CommitIn(t, repo, "Remove the staging app and its DNS records")
	hash := testfix.GitOut(t, repo, "rev-parse", "HEAD")

	line := showCommit(t, repo, hash)
	want := hash[:7] + " Remove the staging app and its DNS records"
	if !strings.Contains(line, want) {
		t.Errorf("the commit row is %q, and it does not hold %q", line, want)
	}
	if strings.Contains(line, hash) {
		t.Errorf("the commit row is %q, and it holds the whole hash", line)
	}
}

// An unresolvable commit must still expose its recorded hash.
func TestWriteTicketWithACommitThatGitDoesNotKnow(t *testing.T) {
	const gone = "0123456789abcdef0123456789abcdef01234567"
	line := showCommit(t, testfix.Repo(t, repoBranch), gone)
	if !strings.Contains(line, gone[:7]) {
		t.Errorf("the commit row is %q, and it does not hold the hash", line)
	}
}

func TestWriteTicketWithNoCommitGivesNoRow(t *testing.T) {
	if line := showCommit(t, testfix.Repo(t, repoBranch), ""); line != "" {
		t.Errorf("the commit row is %q, want none", line)
	}
}

func TestWriteTicketGivesTheBaseBesideTheCommit(t *testing.T) {
	repo := testfix.Repo(t, repoBranch)
	testfix.CommitIn(t, repo, "The commit the work began from")
	base := testfix.GitOut(t, repo, "rev-parse", "HEAD")
	var out bytes.Buffer
	writeTicket(&out, shown{Ticket: store.Ticket{
		ID: 4, Project: store.Project{Path: repo}, Title: "a title",
		Status: store.Ready, Commit: base, Base: base,
	}, ProseFile: proseFile(t.TempDir(), 4)}, time.Now())

	want := "base        " + base[:7] + " The commit the work began from"
	if !strings.Contains(out.String(), want) {
		t.Errorf("the output is %q, and it does not hold %q", out.String(), want)
	}
}

func TestWriteTicketWithoutABaseGivesNoRow(t *testing.T) {
	var out bytes.Buffer
	writeTicket(&out, shown{Ticket: store.Ticket{
		ID: 4, Project: store.Project{Path: t.TempDir()}, Title: "a title",
		Status: store.Ready, Commit: "0123456789abcdef0123456789abcdef01234567",
	}, ProseFile: proseFile(t.TempDir(), 4)}, time.Now())

	if strings.Contains(out.String(), "base") {
		t.Errorf("the output is %q, and it holds a base row", out.String())
	}
}

func TestRunShowJSONReportsTheBaseOfAReadyTicket(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := readyWorktreeIn(t, s, dataDir, repo, "the ticket with a base")
	base := testfix.GitOut(t, repo, "rev-parse", "HEAD")
	worktree := run.WorktreePath(dataDir, id)
	testfix.CommitFileIn(t, worktree, ticketWorkFile, "the ticket change\n", "ticket work")
	commit := testfix.GitOut(t, worktree, "rev-parse", "HEAD")
	if err := s.FinishTicket(id, commit, base, ""); err != nil {
		t.Fatal(err)
	}

	if got := showJSON(t, dataDir, repo, fmt.Sprint(id))["base"]; got != base {
		t.Errorf("base = %#v, want %q", got, base)
	}
}

func TestRunShowJSONReportsNoBaseForATicketWithoutOne(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := readyChangeIn(t, s, dataDir, repo, "the ticket without a base")

	got, held := showJSON(t, dataDir, repo, fmt.Sprint(id))["base"]
	if !held || got != nil {
		t.Errorf("base = %#v (held %v), want null", got, held)
	}
}

func TestWriteTicketGivesLandedOnlyForALandedTicket(t *testing.T) {
	landed := true
	notLanded := false
	for _, tc := range []struct {
		name   string
		answer *bool
		want   bool
	}{{"landed", &landed, true}, {"not landed", &notLanded, false}, {"unknown", nil, false}} {
		var out bytes.Buffer
		writeTicket(&out, shown{Ticket: store.Ticket{
			ID: 4, Project: store.Project{Path: t.TempDir(), DefaultBranch: "main"}, Title: "a title",
			Status: store.Ready,
		}, ProseFile: proseFile(t.TempDir(), 4), Landed: tc.answer}, time.Now())

		if got := strings.Contains(out.String(), "landed      in main"); got != tc.want {
			t.Errorf("%s: row present = %v, want %v; output %q", tc.name, got, tc.want, out.String())
		}
	}
}

func TestRunShowJSONReportsWhetherAReadyTicketLanded(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := readyChangeIn(t, s, dataDir, repo, "the ticket that lands")

	if got := showJSON(t, dataDir, repo, fmt.Sprint(id))["landed"]; got != false {
		t.Errorf("landed before the merge = %#v, want false", got)
	}
	ticket, err := s.Ticket(id)
	if err != nil {
		t.Fatal(err)
	}
	testfix.GitIn(t, repo, "merge", "--no-ff", "-m", "merge the ticket", ticket.Branch)
	if got := showJSON(t, dataDir, repo, fmt.Sprint(id))["landed"]; got != true {
		t.Errorf("landed after the merge = %#v, want true", got)
	}
}

func TestRunShowJSONReportsNoMergeAnswerForALandedTicket(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := readyChangeIn(t, s, dataDir, repo, "the ticket that lands")

	if got := showJSON(t, dataDir, repo, fmt.Sprint(id))["merges_cleanly"]; got != true {
		t.Errorf("merges_cleanly before the merge = %#v, want true", got)
	}
	ticket, err := s.Ticket(id)
	if err != nil {
		t.Fatal(err)
	}
	testfix.GitIn(t, repo, "merge", "--no-ff", "-m", "merge the ticket", ticket.Branch)
	shown := showJSON(t, dataDir, repo, fmt.Sprint(id))
	if shown["landed"] != true || shown["merges_cleanly"] != nil {
		t.Errorf("landed = %#v, merges_cleanly = %#v after the merge, want true and null",
			shown["landed"], shown["merges_cleanly"])
	}
}

func TestRunShowJSONReportsNoLandedAnswerForATicketThatIsNotReady(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := queuedIn(t, s, repo, "the queued ticket")

	got, held := showJSON(t, dataDir, repo, fmt.Sprint(id))["landed"]
	if !held || got != nil {
		t.Errorf("landed = %#v (held %v), want null", got, held)
	}
}

// Verify dg show exposes the session ID while the agent is still running,
// using a fake that starts a session then waits.
func TestRunShowGivesTheSessionOfARunningTicket(t *testing.T) {
	dataDir := t.TempDir()
	_, id, repo := queuedTicket(t, dataDir)
	useFakeAgent(t, dataDir, "wait 1s", "stop end_turn")

	done := make(chan error, 1)
	go func() {
		_, err := runIn(t, dataDir, repo, "run", fmt.Sprint(id))
		done <- err
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		out, err := runIn(t, dataDir, repo, "show", fmt.Sprint(id))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "session") && strings.Contains(out, "fake-1") {
			if !strings.Contains(out, "running") {
				t.Errorf("dg show gives the session on a ticket that is not running:\n%s", out)
			}
			break
		}
		select {
		case err := <-done:
			t.Fatalf("dg run returned (err = %v) and dg show had no session while the agent was alive:\n%s", err, out)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("dg show gave no session after 5s:\n%s", out)
		}
		time.Sleep(10 * time.Millisecond)
	}

	select {
	case err := <-done:
		t.Fatalf("dg run returned (err = %v) before dg show gave the session", err)
	default:
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Field-only output must be raw, without labels, wrapping, or tilde
// abbreviation.
func TestWriteOnlyGivesOneField(t *testing.T) {
	ticket := store.Ticket{
		ID:      4,
		Project: store.Project{Path: "/projects/web-api"},
		Branch:  "delegator/4-remove-the-staging-app",
		Session: "e55e382e-2c88-4de7-a31d-ab8763a0fb5a",
	}
	tests := []struct {
		only onlyField
		want string
	}{
		{onlyProject, "/projects/web-api"},
		{onlyTicket, "/data/tickets/4.md"},
		{onlyWorktree, "/data/worktrees/4"},
		{onlyBranch, "delegator/4-remove-the-staging-app"},
		{onlySession, "e55e382e-2c88-4de7-a31d-ab8763a0fb5a"},
	}
	for _, test := range tests {
		var out bytes.Buffer
		writeOnly(&out, shown{
			Ticket:    ticket,
			ProseFile: proseFile("/data", ticket.ID),
			Worktree:  run.WorktreePath("/data", ticket.ID),
		}, test.only)
		if got, want := out.String(), test.want+"\n"; got != want {
			t.Errorf("--%s-only wrote %q, want %q", test.only, got, want)
		}
	}
}

func TestWriteOnlyWithNoValueWritesNothing(t *testing.T) {
	var out bytes.Buffer
	writeOnly(&out, shown{Ticket: store.Ticket{ID: 4}, ProseFile: proseFile("/data", 4)}, onlyWorktree)
	if got := out.String(); got != "" {
		t.Errorf("--worktree-only wrote %q for a worktree that is not on disk, want nothing", got)
	}
}

// Raw paths keep the full home directory; shells do not expand ~ from
// variables.
func TestWriteOnlyKeepsTheHomeOfAPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, "projects", "web-api")

	var out bytes.Buffer
	writeOnly(&out, shown{
		Ticket:    store.Ticket{ID: 4, Project: store.Project{Path: path}},
		ProseFile: proseFile("/data", 4),
	}, onlyProject)
	if got, want := out.String(), path+"\n"; got != want {
		t.Errorf("--project-only wrote %q, want %q", got, want)
	}
}

func TestRunShowWithAnOnlyFlagGivesTheFieldAlone(t *testing.T) {
	dataDir := t.TempDir()
	s, id, repo := readyTicket(t, dataDir)
	ticket, err := s.Ticket(id)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		flag string
		want string
	}{
		{"--project-only", repo},
		{"--ticket-only", proseFile(dataDir, id)},
		{"--worktree-only", run.WorktreePath(dataDir, id)},
		{"--branch-only", ticket.Branch},
	}
	for _, test := range tests {
		out, err := runIn(t, dataDir, repo, "show", fmt.Sprint(id), test.flag)
		if err != nil {
			t.Fatal(err)
		}
		if want := test.want + "\n"; out != want {
			t.Errorf("dg show %s wrote %q, want %q", test.flag, out, want)
		}
	}
}

// The first field-only flag wins in command-line order.
func TestRunShowWithTwoOnlyFlagsTakesTheFirst(t *testing.T) {
	dataDir := t.TempDir()
	s, id, repo := readyTicket(t, dataDir)
	ticket, err := s.Ticket(id)
	if err != nil {
		t.Fatal(err)
	}

	out, err := runIn(t, dataDir, repo, "show", fmt.Sprint(id), "--branch-only", "--project-only")
	if err != nil {
		t.Fatal(err)
	}
	if want := ticket.Branch + "\n"; out != want {
		t.Errorf("dg show --branch-only --project-only wrote %q, want %q", out, want)
	}

	out, err = runIn(t, dataDir, repo, "show", fmt.Sprint(id), "--project-only", "--branch-only")
	if err != nil {
		t.Fatal(err)
	}
	if want := repo + "\n"; out != want {
		t.Errorf("dg show --project-only --branch-only wrote %q, want %q", out, want)
	}
}

// Implicit selection follows ready position, not ID; finish the second-
// created ticket first.
func TestRunShowWithNoIDTakesTheHeadOfReady(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)

	later := queuedIn(t, s, repo, "the ticket that finished last")
	head := queuedIn(t, s, repo, "the ticket that finished first")
	branch := finishIn(t, s, head)
	finishIn(t, s, later)
	assertReadyOrder(t, s, head, later)

	out, err := runIn(t, dataDir, repo, "show")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "the ticket that finished first") {
		t.Errorf("dg show with no id gave:\n%s\nwant the ticket %d", out, head)
	}

	out, err = runIn(t, dataDir, repo, "show", "--branch-only")
	if err != nil {
		t.Fatal(err)
	}
	if want := branch + "\n"; out != want {
		t.Errorf("dg show --branch-only with no id wrote %q, want %q", out, want)
	}
}

// twoProjects creates one ready ticket per project, with the other project
// finishing first to expose unscoped selection.
func twoProjects(t *testing.T) (dataDir, mine, other string, mineID, otherID int64) {
	t.Helper()
	dataDir = t.TempDir()
	mine = testfix.Repo(t, repoBranch)
	other = testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)

	otherID = queuedIn(t, s, other, "the ticket of the other project")
	mineID = queuedIn(t, s, mine, "the ticket of this project")
	finishAtTipIn(t, s, otherID)
	finishAtTipIn(t, s, mineID)
	return dataDir, mine, other, mineID, otherID
}

// Implicit selection must stay within the requested project.
func TestRunShowWithNoIDSkipsAnotherProject(t *testing.T) {
	dataDir, mine, _, _, _ := twoProjects(t)

	out, err := runIn(t, dataDir, mine, "show")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "the ticket of this project") {
		t.Errorf("dg show with no id gave:\n%s\nwant the ticket of the project it ran in", out)
	}
}

func TestRunShowWithNoIDTakesTheProjectOfTheFlag(t *testing.T) {
	dataDir, mine, other, _, _ := twoProjects(t)

	relative, err := filepath.Rel(mine, other)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{other, relative} {
		out, err := runIn(t, dataDir, mine, "show", "--project", dir)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "the ticket of the other project") {
			t.Errorf("dg show --project %s gave:\n%s\nwant the ticket of that project", dir, out)
		}
	}
}

// Report no ready ticket for this project without selecting another project's
// work.
func TestRunShowWithNoIDAndNoReadyTicket(t *testing.T) {
	dataDir := t.TempDir()
	mine := testfix.Repo(t, repoBranch)
	other := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)

	finishIn(t, s, queuedIn(t, s, other, "the ticket of the other project"))
	queuedIn(t, s, mine, "the ticket that waits for a run")

	out, err := runIn(t, dataDir, mine, "show")
	if err == nil {
		t.Fatalf("dg show with no ready ticket wrote:\n%s\nwant an error", out)
	}
	if !strings.Contains(err.Error(), "ready") {
		t.Errorf("err = %v, and it does not say that no ticket is ready", err)
	}
	if !strings.Contains(err.Error(), mine) {
		t.Errorf("err = %v, and it does not name the project %s", err, mine)
	}
	if out != "" {
		t.Errorf("dg show wrote %q, want nothing", out)
	}
}

func TestRunShowWithNoIDOutsideAProject(t *testing.T) {
	out, err := runIn(t, t.TempDir(), t.TempDir(), "show")
	if !errors.Is(err, project.ErrNotARepository) {
		t.Fatalf("err = %v, want ErrNotARepository", err)
	}
	if out != "" {
		t.Errorf("dg show wrote %q, want nothing", out)
	}
}

// Explicit IDs may select tickets from any project.
func TestRunShowWithAnIDTakesATicketOfAnotherProject(t *testing.T) {
	dataDir, mine, _, _, otherID := twoProjects(t)

	out, err := runIn(t, dataDir, mine, "show", fmt.Sprint(otherID))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "the ticket of the other project") {
		t.Errorf("dg show %d gave:\n%s\nwant the ticket of the other project", otherID, out)
	}
}

// RPC exposes structured ticket data without parsing terminal text.
func TestRunShowJSONHoldsEachField(t *testing.T) {
	dataDir := t.TempDir()
	s, id, repo := readyTicket(t, dataDir)
	testfix.SetSession(t, s.DataDir(), id, "e55e382e-2c88-4de7-a31d-ab8763a0fb5a")
	const prose = "Remove the app, the volume and the records of the DNS."
	if err := os.WriteFile(proseFile(dataDir, id), []byte(prose+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ticket, err := s.Ticket(id)
	if err != nil {
		t.Fatal(err)
	}

	got := showJSON(t, dataDir, repo, fmt.Sprint(id))

	keys := slices.Sorted(maps.Keys(got))
	if want := slices.Sorted(slices.Values(jsonFields)); !slices.Equal(keys, want) {
		t.Errorf("RPC show result holds the keys %v, want %v", keys, want)
	}
	if got["id"] != float64(id) {
		t.Errorf("id = %v, want %d", got["id"], id)
	}
	want := map[string]any{
		"title":    ticket.Title,
		"status":   string(ticket.Status),
		"project":  repo,
		"ticket":   proseFile(dataDir, id),
		"worktree": run.WorktreePath(dataDir, id),
		"branch":   ticket.Branch,
		"session":  "e55e382e-2c88-4de7-a31d-ab8763a0fb5a",
		"commit":   ticket.Commit,
		"prose":    prose,
	}
	for key, want := range want {
		if got[key] != want {
			t.Errorf("%s = %v, want %v", key, got[key], want)
		}
	}
	if _, err := time.Parse(time.RFC3339, fmt.Sprint(got["created"])); err != nil {
		t.Errorf("created = %v, want a time of RFC 3339", got["created"])
	}
}

// JSON paths must remain absolute for use by other commands.
func TestRunShowJSONGivesTheFullPaths(t *testing.T) {
	dataDir := t.TempDir()
	_, id, repo := readyTicket(t, dataDir)
	// Use paths under home to exercise abbreviation boundaries.
	t.Setenv("HOME", filepath.Dir(dataDir))

	got := showJSON(t, dataDir, repo, fmt.Sprint(id))

	for _, key := range []string{"project", "ticket", "worktree"} {
		path, ok := got[key].(string)
		if !ok {
			t.Fatalf("%s = %v, want a path", key, got[key])
		}
		if !filepath.IsAbs(path) || strings.Contains(path, "~") {
			t.Errorf("%s = %q, want a full path with no tilde", key, path)
		}
	}
}

func TestRunShowJSONGivesNullForAFieldWithNoValue(t *testing.T) {
	dataDir := t.TempDir()
	_, id, repo := queuedTicket(t, dataDir)

	got := showJSON(t, dataDir, repo, fmt.Sprint(id))

	for _, key := range []string{"worktree", "branch", "session", "commit", "accepted"} {
		if value, held := got[key]; !held || value != nil {
			t.Errorf("%s = %v for a ticket in the queue, want null", key, value)
		}
	}
	for _, key := range []string{"depends_on", "blocks"} {
		if value, ok := got[key].([]any); !ok || len(value) != 0 {
			t.Errorf("%s = %#v for a ticket with no links, want []", key, got[key])
		}
	}
}

// The desktop app reads the chat action before it opens a terminal, and a
// ticket whose conversation chat can continue gives no reason.
func TestRunShowJSONGivesNoChatReasonForATicketThatCanChat(t *testing.T) {
	dataDir := t.TempDir()
	id, repo, _ := chattableTicket(t, dataDir)

	assertAvailable(t, dataDir, repo, id, "chat")
}

// show runs the checks of chat, and those checks must leave nothing behind:
// the project cache belongs to a chat that starts.
func TestRunShowJSONMakesNoProjectCache(t *testing.T) {
	dataDir := t.TempDir()
	id, repo, _ := chattableTicket(t, dataDir)
	ticket := testfix.ReadTicket(t, dataDir, id)
	cacheDir := run.ProjectCachePath(dataDir, ticket.Project.ID)
	if err := os.RemoveAll(cacheDir); err != nil {
		t.Fatal(err)
	}

	assertAvailable(t, dataDir, repo, id, "chat")
	if _, err := os.Stat(cacheDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dg show made the project cache at %q: %v", cacheDir, err)
	}
}

// show gives the words that chat would print, so the desktop can report the
// reason without opening a terminal to find it.
func TestRunShowJSONGivesTheReasonChatWouldPrint(t *testing.T) {
	for _, test := range []struct {
		name  string
		build func(t *testing.T, dataDir string) (id int64, repo, want string)
	}{
		{"a run holds the session", func(t *testing.T, dataDir string) (int64, string, string) {
			s, id, repo, _ := runningTicket(t, dataDir)
			testfix.SetSession(t, s.DataDir(), id, "session-of-the-run")
			return id, repo, fmt.Sprintf(
				"ticket %d is running. Wait until the current process finishes and the ticket is ready.", id)
		}},
		{"the ticket has not run", func(t *testing.T, dataDir string) (int64, string, string) {
			_, id, repo := queuedTicket(t, dataDir)
			return id, repo, fmt.Sprintf("ticket %d has no session: it has not run yet", id)
		}},
		{"the run opened no session", func(t *testing.T, dataDir string) (int64, string, string) {
			s, id, repo := failedTicket(t, dataDir)
			log := writeRunLog(t, dataDir, id, "2026-10-27T16-53-44.689.log",
				"delegator: configure agent \"claude\": model \"model-v9\" is unavailable\n")
			held, err := s.Run(id)
			if err != nil {
				t.Fatal(err)
			}
			return id, repo, fmt.Sprintf(
				"ticket %d has no session: run %d ended before the agent opened one\n"+
					"View the run log for more details: %s", id, held.ID, log)
		}},
		{"the worktree is gone", func(t *testing.T, dataDir string) (int64, string, string) {
			id, repo, _ := chattableTicket(t, dataDir)
			worktree := run.WorktreePath(dataDir, id)
			if err := os.RemoveAll(worktree); err != nil {
				t.Fatal(err)
			}
			return id, repo, fmt.Sprintf("the worktree of ticket %d is gone: %s", id, worktree)
		}},
		{"the agent opens no session", func(t *testing.T, dataDir string) (int64, string, string) {
			id, repo, _ := chattableTicket(t, dataDir)
			s := testfix.OpenStore(t, dataDir)
			if err := s.SaveAgent(store.Agent{Name: "claude", Argv: []string{"claude-agent-acp"}}); err != nil {
				t.Fatal(err)
			}
			return id, repo, `agent "claude" does not support resuming chat sessions`
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dataDir := t.TempDir()
			id, repo, want := test.build(t, dataDir)

			if reason := refusalIn(t, dataDir, repo, id, "chat"); reason != want {
				t.Errorf("actions.chat.reason = %q, want %q", reason, want)
			}
			useChat(t, "true")
			_, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(id))
			if err == nil {
				t.Fatalf("dg chat continued ticket %d", id)
			}
			if err.Error() != want {
				t.Errorf("dg chat error = %q, want %q", err, want)
			}
		})
	}
}

// The desktop app reads the accept action before it offers its Accept button,
// and a ready ticket gives no reason.
func TestRunShowJSONGivesNoAcceptReasonForAReadyTicket(t *testing.T) {
	dataDir := t.TempDir()
	_, id, repo := readyTicket(t, dataDir)

	assertAvailable(t, dataDir, repo, id, "accept")
}

// show gives the words that accept would print for a status that refuses it,
// so the desktop can report the reason instead of starting a subprocess to
// find it.
func TestRunShowJSONGivesTheStatusReasonAcceptWouldPrint(t *testing.T) {
	for _, test := range []struct {
		name  string
		build func(t *testing.T, dataDir string) (id int64, repo, want string)
	}{
		{"the ticket is queued", func(t *testing.T, dataDir string) (int64, string, string) {
			_, id, repo := queuedTicket(t, dataDir)
			return id, repo, "invalid ticket state change: queued to done"
		}},
		{"the ticket is running", func(t *testing.T, dataDir string) (int64, string, string) {
			_, id, repo, _ := runningTicket(t, dataDir)
			return id, repo, "invalid ticket state change: running to done"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dataDir := t.TempDir()
			id, repo, want := test.build(t, dataDir)

			if reason := refusalIn(t, dataDir, repo, id, "accept"); reason != want {
				t.Errorf("actions.accept.reason = %q, want %q", reason, want)
			}
			if got := acceptErrorIn(t, dataDir, repo, id); got != want {
				t.Errorf("dg accept error = %q, want %q", got, want)
			}
		})
	}
}

// The merge of the branch and the state of the worktree belong to the run of
// accept, which validates both when the person clicks. Reporting them here
// would disable a button over an answer that a merge in another window has
// already made wrong.
func TestRunShowJSONGivesNoAcceptReasonForAValidationAcceptMakesItself(t *testing.T) {
	for _, test := range []struct {
		name  string
		build func(t *testing.T, dataDir string) (id int64, repo string)
	}{
		{"the branch is not merged", func(t *testing.T, dataDir string) (int64, string) {
			s, id, repo := readyTicket(t, dataDir)
			commitReadyWork(t, s, dataDir, id)
			return id, repo
		}},
		{"the worktree is dirty", func(t *testing.T, dataDir string) (int64, string) {
			s, id, repo := readyTicket(t, dataDir)
			ticket := commitReadyWork(t, s, dataDir, id)
			testfix.GitIn(t, repo, "merge", "-q", "--ff-only", ticket.Branch)
			path := filepath.Join(run.WorktreePath(dataDir, id), "not-committed.txt")
			if err := os.WriteFile(path, []byte("untracked\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			return id, repo
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dataDir := t.TempDir()
			id, repo := test.build(t, dataDir)

			assertAvailable(t, dataDir, repo, id, "accept")
			if acceptErrorIn(t, dataDir, repo, id) == "" {
				t.Error("dg accept refused with no message")
			}
		})
	}
}

// The desktop app reads the cancel action before it offers its Cancel button,
// and cancel closes a ticket in any status that is not closed already.
func TestRunShowJSONGivesNoCancelReasonForATicketThatIsOpen(t *testing.T) {
	for _, test := range []struct {
		name  string
		build func(t *testing.T, dataDir string) (id int64, repo string)
	}{
		{"the ticket is queued", func(t *testing.T, dataDir string) (int64, string) {
			_, id, repo := queuedTicket(t, dataDir)
			return id, repo
		}},
		{"the ticket is running", func(t *testing.T, dataDir string) (int64, string) {
			_, id, repo, _ := runningTicket(t, dataDir)
			return id, repo
		}},
		{"the ticket is ready", func(t *testing.T, dataDir string) (int64, string) {
			_, id, repo := readyTicket(t, dataDir)
			return id, repo
		}},
		{"the ticket failed", func(t *testing.T, dataDir string) (int64, string) {
			_, id, repo := failedTicket(t, dataDir)
			return id, repo
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dataDir := t.TempDir()
			id, repo := test.build(t, dataDir)

			assertAvailable(t, dataDir, repo, id, "cancel")
		})
	}
}

// Stopping the agent is cancel's own work and no ticket refuses it for that
// reason, so a closed status is the whole rule. show gives the words that
// cancel would print for one.
func TestRunShowJSONGivesTheStatusReasonCancelWouldPrint(t *testing.T) {
	for _, test := range []struct {
		status store.TicketStatus
		want   string
	}{
		{store.Done, "invalid ticket state change: done to cancelled"},
		{store.Cancelled, "invalid ticket state change: cancelled to cancelled"},
	} {
		t.Run(string(test.status), func(t *testing.T) {
			dataDir := t.TempDir()
			id, repo := closedTicket(t, dataDir, test.status)

			if reason := refusalIn(t, dataDir, repo, id, "cancel"); reason != test.want {
				t.Errorf("actions.cancel.reason = %q, want %q", reason, test.want)
			}
			if got := cancelErrorIn(t, dataDir, repo, id); got != test.want {
				t.Errorf("dg cancel error = %q, want %q", got, test.want)
			}
		})
	}
}

// The desktop app reads the restart action before it offers its Restart
// button, and a failed ticket is the one restart takes.
func TestRunShowJSONGivesNoRestartReasonForAFailedTicket(t *testing.T) {
	dataDir := t.TempDir()
	_, id, repo := failedTicket(t, dataDir)

	assertAvailable(t, dataDir, repo, id, "restart")
}

// The status is restart's whole rule, and show gives the words that restart
// would print for a ticket in any other one.
func TestRunShowJSONGivesTheStatusReasonRestartWouldPrint(t *testing.T) {
	for _, test := range []struct {
		status store.TicketStatus
		build  func(t *testing.T, dataDir string) (id int64, repo string)
		want   string
	}{
		{store.Queued, func(t *testing.T, dataDir string) (int64, string) {
			_, id, repo := queuedTicket(t, dataDir)
			return id, repo
		}, "invalid ticket state change: the ticket is queued, and only a failed ticket restarts"},
		{store.Running, func(t *testing.T, dataDir string) (int64, string) {
			_, id, repo, _ := runningTicket(t, dataDir)
			return id, repo
		}, "invalid ticket state change: the ticket is running, and only a failed ticket restarts"},
		{store.Ready, func(t *testing.T, dataDir string) (int64, string) {
			_, id, repo := readyTicket(t, dataDir)
			return id, repo
		}, "invalid ticket state change: the ticket is ready, and only a failed ticket restarts"},
		{store.Done, func(t *testing.T, dataDir string) (int64, string) {
			return closedTicket(t, dataDir, store.Done)
		}, "invalid ticket state change: the ticket is done, and only a failed ticket restarts"},
		{store.Cancelled, func(t *testing.T, dataDir string) (int64, string) {
			return closedTicket(t, dataDir, store.Cancelled)
		}, "invalid ticket state change: the ticket is cancelled, and only a failed ticket restarts"},
	} {
		t.Run(string(test.status), func(t *testing.T) {
			dataDir := t.TempDir()
			id, repo := test.build(t, dataDir)

			if reason := refusalIn(t, dataDir, repo, id, "restart"); reason != test.want {
				t.Errorf("actions.restart.reason = %q, want %q", reason, test.want)
			}
			if got := restartErrorIn(t, dataDir, repo, id); got != test.want {
				t.Errorf("dg restart error = %q, want %q", got, test.want)
			}
		})
	}
}

// The desktop app reads the edit action before it offers its Edit button, and
// a queued ticket is the one edit changes.
func TestRunShowJSONGivesNoEditReasonForAQueuedTicket(t *testing.T) {
	dataDir := t.TempDir()
	_, id, repo := queuedTicket(t, dataDir)

	assertAvailable(t, dataDir, repo, id, "edit")
}

// The status is edit's whole rule, and show gives the words that edit would
// print for a ticket in any other one. A running ticket is pointed at chat
// instead.
func TestRunShowJSONGivesTheStatusReasonEditWouldPrint(t *testing.T) {
	for _, test := range []struct {
		status store.TicketStatus
		want   string
	}{
		{store.Running, "ticket %[1]d is running: after the run, use dg ticket chat %[1]d to ask for changes"},
		{store.Ready, "ticket %[1]d is ready: only a ticket in the queue can be changed"},
		{store.Failed, "ticket %[1]d is failed: only a ticket in the queue can be changed"},
		{store.Done, "ticket %[1]d is done: only a ticket in the queue can be changed"},
		{store.Cancelled, "ticket %[1]d is cancelled: only a ticket in the queue can be changed"},
	} {
		t.Run(string(test.status), func(t *testing.T) {
			dataDir := t.TempDir()
			id, repo := ticketWithStatus(t, dataDir, test.status)
			want := fmt.Sprintf(test.want, id)

			if reason := refusalIn(t, dataDir, repo, id, "edit"); reason != want {
				t.Errorf("actions.edit.reason = %q, want %q", reason, want)
			}
			if got := editErrorIn(t, dataDir, repo, id); got != want {
				t.Errorf("dg edit error = %q, want %q", got, want)
			}
		})
	}
}

// A consumer that draws one control per action needs to know which actions a
// ticket has no subject for, and for edit that is not the same question as
// whether edit can run: a running ticket refuses the edit and the person still
// needs to be told to wait for the run and use chat.
func TestRunShowJSONReportsWhetherEditAppliesToTheStatus(t *testing.T) {
	for _, test := range []struct {
		status store.TicketStatus
		want   bool
	}{
		{store.Queued, true},
		{store.Running, true},
		{store.Ready, true},
		{store.Failed, true},
		{store.Done, false},
		{store.Cancelled, false},
	} {
		t.Run(string(test.status), func(t *testing.T) {
			dataDir := t.TempDir()
			id, repo := ticketWithStatus(t, dataDir, test.status)

			action := actionIn(t, dataDir, repo, id, "edit")
			if action["applicable"] != test.want {
				t.Errorf("actions.edit.applicable = %#v, want %v", action["applicable"], test.want)
			}
		})
	}
}

// A consumer that draws one control per action needs to know which actions a
// ticket has no subject for, and for chat that is not the same question as
// whether chat can run: a running ticket refuses chat and still holds the
// conversation the person wants back when the run ends.
func TestRunShowJSONReportsWhetherChatAppliesToTheStatus(t *testing.T) {
	for _, test := range []struct {
		status store.TicketStatus
		want   bool
	}{
		{store.Queued, false},
		{store.Running, true},
		{store.Ready, true},
		{store.Failed, true},
		{store.Done, false},
		{store.Cancelled, true},
	} {
		t.Run(string(test.status), func(t *testing.T) {
			dataDir := t.TempDir()
			id, repo := ticketWithStatus(t, dataDir, test.status)

			action := actionIn(t, dataDir, repo, id, "chat")
			if action["applicable"] != test.want {
				t.Errorf("actions.chat.applicable = %#v, want %v", action["applicable"], test.want)
			}
		})
	}
}

// The desktop reads the diff action before it offers its review control, and a
// branch that holds work above the default branch is the change diff opens.
func TestRunShowJSONGivesNoDiffReasonForABranchWithACommit(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := readyChangeIn(t, s, dataDir, repo, "the ticket with a change")

	assertAvailable(t, dataDir, repo, id, "diff")
}

// A ready ticket whose worktree a person removed has nothing to compare, and
// the reason names the worktree the comparison wanted.
func TestRunShowJSONRefusesDiffForATicketWithoutAWorktree(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := queuedIn(t, s, repo, "the ticket whose worktree a person removed")
	finishIn(t, s, id)

	reason := refusalIn(t, dataDir, repo, id, "diff")
	for _, want := range []string{
		fmt.Sprintf("the worktree of ticket %d is gone", id),
		run.WorktreePath(dataDir, id),
	} {
		if !strings.Contains(reason, want) {
			t.Errorf("actions.diff.reason = %q does not name %q", reason, want)
		}
	}
}

// The entry gives the words the command would print, so a person who reads one
// of them cannot be told the other.
func TestRunShowJSONGivesTheReasonDiffWouldPrint(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := readyWorktreeIn(t, s, dataDir, repo, "the ticket that committed nothing")

	reason := refusalIn(t, dataDir, repo, id, "diff")

	_, err := runIn(t, dataDir, repo, "ticket", "diff", fmt.Sprint(id))
	if err == nil {
		t.Fatal("dg ticket diff opened a branch that holds no commit")
	}
	if reason != err.Error() {
		t.Errorf("actions.diff.reason = %q, want the error of the command %q", reason, err)
	}
}

// The desktop reads ticket.show on each selection and each refresh, so the
// diff entry of a ticket whose worktree is gone must cost no process: the
// worktree is read before the base branch resolves.
func TestRunShowJSONAnswersDiffWithoutGitForATicketWithoutAWorktree(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := queuedIn(t, s, repo, "the ticket whose worktree a person removed")
	finishIn(t, s, id)
	withoutGit(t)

	refusalIn(t, dataDir, repo, id, "diff")
}

// A ready ticket waits for a person to accept it and a done ticket keeps its
// recorded range, so a consumer draws its review control for those two and
// leaves the control out of every other status.
func TestRunShowJSONReportsDiffApplicableOnlyForAReadyOrADoneTicket(t *testing.T) {
	for _, status := range everyStatus {
		t.Run(string(status), func(t *testing.T) {
			dataDir := t.TempDir()
			id, repo := ticketWithStatus(t, dataDir, status)

			action := actionIn(t, dataDir, repo, id, "diff")
			want := status == store.Ready || status == store.Done
			if action["applicable"] != want {
				t.Errorf("actions.diff.applicable = %#v, want %t", action["applicable"], want)
			}
		})
	}
}

// The entry refuses on the status before it reads the worktree, so a ticket
// nobody reviews is answered from the store alone and the reason names the
// status that holds the control back.
func TestRunShowJSONRefusesDiffWithTheStatusOfATicketOutsideReadyAndDone(t *testing.T) {
	for _, status := range everyStatus {
		if status == store.Ready || status == store.Done {
			continue
		}
		t.Run(string(status), func(t *testing.T) {
			dataDir := t.TempDir()
			id, repo := ticketWithStatus(t, dataDir, status)
			withoutGit(t)

			reason := refusalIn(t, dataDir, repo, id, "diff")
			for _, want := range []string{
				fmt.Sprintf("ticket %d is %s", id, status),
				"only a ready or a done ticket holds a change to review",
			} {
				if !strings.Contains(reason, want) {
					t.Errorf("actions.diff.reason = %q does not name %q", reason, want)
				}
			}
		})
	}
}

// Tickets run in parallel, so the default branch moves while one is in work.
// A ticket whose change still lands on top of it gives the answer that lets a
// consumer leave it unmarked.
func TestRunShowJSONReportsACleanMergeForAReadyTicket(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := readyChangeIn(t, s, dataDir, repo, "the ticket that still lands")
	testfix.CommitFileIn(t, repo, "other.txt", "the change of another ticket\n", "another ticket landed")

	if answer := mergeAnswerIn(t, dataDir, repo, id); answer != true {
		t.Errorf("merges_cleanly = %#v, want true", answer)
	}
}

// The person finds a conflict when they merge the branch today. The answer
// names it while the ticket waits for review instead.
func TestRunShowJSONReportsAConflictWithTheDefaultBranch(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := readyChangeIn(t, s, dataDir, repo, "the ticket the default branch overtook")
	landConflictingChange(t, repo)

	if answer := mergeAnswerIn(t, dataDir, repo, id); answer != false {
		t.Errorf("merges_cleanly = %#v, want false", answer)
	}
}

// Only a ready ticket holds a change waiting to be merged, so every other
// status gives no answer rather than a false one a consumer would mark.
func TestRunShowJSONGivesNoMergeAnswerOutsideReady(t *testing.T) {
	for _, status := range everyStatus {
		if status == store.Ready {
			continue
		}
		t.Run(string(status), func(t *testing.T) {
			dataDir := t.TempDir()
			id, repo := ticketWithStatus(t, dataDir, status)

			if answer := mergeAnswerIn(t, dataDir, repo, id); answer != nil {
				t.Errorf("merges_cleanly = %#v for a %s ticket, want null", answer, status)
			}
		})
	}
}

// A run can reach ready without reporting a commit, and there is then nothing
// to merge and no answer to give.
func TestRunShowJSONGivesNoMergeAnswerForAReadyTicketWithNoCommit(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := queuedIn(t, s, repo, "the ticket that reported no commit")
	finishIn(t, s, id)

	if answer := mergeAnswerIn(t, dataDir, repo, id); answer != nil {
		t.Errorf("merges_cleanly = %#v for a ticket with no commit, want null", answer)
	}
}

// The desktop reads ticket.show on each selection and each refresh, so a
// ticket with nothing to merge must cost no process: the status is read before
// the merge.
func TestRunShowJSONAnswersTheMergeWithoutGitOutsideReady(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := queuedIn(t, s, repo, "the ticket in the queue")
	withoutGit(t)

	if answer := mergeAnswerIn(t, dataDir, repo, id); answer != nil {
		t.Errorf("merges_cleanly = %#v for a queued ticket, want null", answer)
	}
}

// The person reads the text form, and the line tells them which branch the
// change no longer lands on.
func TestRunShowNamesTheBranchTheChangeConflictsWith(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	id := readyChangeIn(t, s, dataDir, repo, "the ticket the default branch overtook")
	landConflictingChange(t, repo)

	out, err := runIn(t, dataDir, repo, "show", fmt.Sprint(id))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "conflicts with "+repoBranch) {
		t.Errorf("dg show does not name the branch the change conflicts with:\n%s", out)
	}
}

// A clean ticket is the ordinary one, and a line on every one of them would
// bury the ticket that needs the person.
func TestWriteTicketWritesNoMergeLineForACleanTicket(t *testing.T) {
	ticket := store.Ticket{
		ID:      4,
		Project: store.Project{Path: "/projects/web-api", DefaultBranch: repoBranch},
		Title:   "Remove the staging app",
		Status:  store.Ready,
	}
	for name, answer := range map[string]*bool{"clean": new(true), "unknown": nil} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			writeTicket(&out, shown{
				Ticket:        ticket,
				ProseFile:     proseFile("/data", ticket.ID),
				MergesCleanly: answer,
			}, testNow)

			if strings.Contains(out.String(), "conflicts") {
				t.Errorf("dg show holds a conflict line for a %s ticket:\n%s", name, out.String())
			}
		})
	}
}

// Accept, cancel and restart each refuse on the status alone, so a refusal and
// an absence say the same thing and the two fields of an entry hold the same
// answer.
func TestRunShowJSONReportsTheStatusActionsApplicableWhenAvailable(t *testing.T) {
	for _, status := range everyStatus {
		t.Run(string(status), func(t *testing.T) {
			dataDir := t.TempDir()
			id, repo := ticketWithStatus(t, dataDir, status)

			for _, operation := range []string{"accept", "cancel", "restart"} {
				action := actionIn(t, dataDir, repo, id, operation)
				if action["applicable"] != action["available"] {
					t.Errorf("actions.%s.applicable = %#v, want %#v, the value of available",
						operation, action["applicable"], action["available"])
				}
			}
		})
	}
}

// Structured show preserves the complete dependency graph in store order,
// including links to completed tickets and links in the reverse direction.
func TestRunShowJSONGivesEveryDependencyLink(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	first := queuedIn(t, s, repo, "the completed prerequisite")
	second := queuedIn(t, s, repo, "the other prerequisite")
	target := queuedIn(t, s, repo, "the linked ticket")
	firstDependent := queuedIn(t, s, repo, "the first dependent")
	secondDependent := queuedIn(t, s, repo, "the second dependent")

	if err := s.AddDependencies(target, second, first); err != nil {
		t.Fatal(err)
	}
	if err := s.AddDependencies(secondDependent, target); err != nil {
		t.Fatal(err)
	}
	if err := s.AddDependencies(firstDependent, target); err != nil {
		t.Fatal(err)
	}
	finishIn(t, s, first)
	if err := s.ChangeStatus(first, store.Done); err != nil {
		t.Fatal(err)
	}

	got := showJSON(t, dataDir, repo, fmt.Sprint(target))
	dependsOn, ok := got["depends_on"].([]any)
	if !ok {
		t.Fatalf("depends_on = %#v, want an array", got["depends_on"])
	}
	if want := []any{float64(first), float64(second)}; !slices.Equal(dependsOn, want) {
		t.Errorf("depends_on = %#v, want %#v", got["depends_on"], want)
	}
	blocks, ok := got["blocks"].([]any)
	if !ok {
		t.Fatalf("blocks = %#v, want an array", got["blocks"])
	}
	if want := []any{float64(firstDependent), float64(secondDependent)}; !slices.Equal(blocks, want) {
		t.Errorf("blocks = %#v, want %#v", got["blocks"], want)
	}
}

func TestRunShowJSONGivesTheTimeOfTheAcceptance(t *testing.T) {
	dataDir := t.TempDir()
	_, id, repo := readyTicket(t, dataDir)
	if _, err := runIn(t, dataDir, repo, "accept", fmt.Sprint(id)); err != nil {
		t.Fatal(err)
	}

	got := showJSON(t, dataDir, repo, fmt.Sprint(id))

	if _, err := time.Parse(time.RFC3339, fmt.Sprint(got["accepted"])); err != nil {
		t.Errorf("accepted = %v, want a time of RFC 3339", got["accepted"])
	}
}

// A missing ticket returns an RPC error without a ticket result.
func TestRunShowJSONWithATicketThatIsNotThere(t *testing.T) {
	out, err := rpcIn(t, t.TempDir(), testfix.Repo(t, repoBranch),
		`{"jsonrpc":"2.0","method":"show","params":{"args":[9999]},"id":1}`)
	if err != nil {
		t.Fatal(err)
	}
	response := rpcObject(t, out)
	if failure, ok := response["error"].(map[string]any); !ok || failure["code"] != float64(codeNoTicket) {
		t.Fatalf("response = %#v, want an error", response)
	}
	if _, ok := response["result"]; ok {
		t.Fatalf("response = %#v, want no result", response)
	}
}

// Leave <, >, and & unescaped so Markdown remains readable in JSON outside
// HTML.
func TestRunShowJSONKeepsTheCharactersOfTheProse(t *testing.T) {
	dataDir := t.TempDir()
	_, id, repo := queuedTicket(t, dataDir)
	const prose = "Take <staging> out of the DNS & the load balancer."
	if err := os.WriteFile(proseFile(dataDir, id), []byte(prose), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := rpcIn(t, dataDir, repo, fmt.Sprintf(`{"jsonrpc":"2.0","method":"show","params":{"args":[%d]},"id":1}`, id))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, prose) {
		t.Errorf("RPC show result does not hold the prose as it is:\n%s", out)
	}
}
