package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alcubie/delegator/internal/project"
	"github.com/alcubie/delegator/internal/run"
	"github.com/alcubie/delegator/internal/store"
	"github.com/alcubie/delegator/internal/testfix"
)

// started records launch arguments and directory. The zero value means no
// launch.
type started struct {
	argv []string
	dir  string
	cmd  *exec.Cmd
}

// useChat records the requested launch and substitutes a harmless program so
// dg chat still waits for a real exit status.
func useChat(t *testing.T, program string) *started {
	t.Helper()
	var record started
	saved := chat
	chat = func(argv []string, dir string) *exec.Cmd {
		cmd := exec.Command(program)
		record = started{argv: argv, dir: dir, cmd: cmd}
		return cmd
	}
	t.Cleanup(func() { chat = saved })
	return &record
}

// resumeArgv is the command that opens a session of claude in a terminal, the
// argv dg chat builds from the table of agents.
func resumeArgv(session string) []string {
	return []string{"claude", "--resume", session}
}

// chattableTicket creates a non-running ticket with a saved session and
// existing worktree, returning ID, repository, and session.
func chattableTicket(t *testing.T, dataDir string) (int64, string, string) {
	return chattableTicketWithAgent(t, dataDir, "claude")
}

func chattableTicketWithAgent(t *testing.T, dataDir, agent string) (int64, string, string) {
	t.Helper()
	s, ticketID, repo, commit := runningTicketWithAgent(t, dataDir, agent)
	const session = "session-of-the-run"
	testfix.SetSession(t, s.DataDir(), ticketID, session)
	if err := s.FinishTicket(ticketID, commit, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(run.WorktreePath(dataDir, ticketID), 0o700); err != nil {
		t.Fatal(err)
	}
	return ticketID, repo, session
}

// writeRunLog puts one run log in a ticket's log directory and returns its
// path.
func writeRunLog(t *testing.T, dataDir string, id int64, name, content string) string {
	t.Helper()
	dir := run.LogDirPath(dataDir, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// chattableIn creates a resumable ticket in repo with the supplied session
// ID.
func chattableIn(t *testing.T, s *store.Store, dataDir, repo, title, session string) int64 {
	t.Helper()
	id := queuedIn(t, s, repo, title)
	finishIn(t, s, id)
	testfix.SetSession(t, s.DataDir(), id, session)
	if err := os.MkdirAll(run.WorktreePath(dataDir, id), 0o700); err != nil {
		t.Fatal(err)
	}
	return id
}

// twoChattableProjects makes two repositories, each with one ready ticket that
// dg chat can continue. It returns the data directory, the two repositories,
// and the session of each ticket.
func twoChattableProjects(t *testing.T) (dataDir, mine, other, mineSession, otherSession string) {
	t.Helper()
	dataDir = t.TempDir()
	mine = testfix.Repo(t, repoBranch)
	other = testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)

	mineSession, otherSession = "session-of-this-project", "session-of-the-other-project"
	chattableIn(t, s, dataDir, other, "the ticket of the other project", otherSession)
	chattableIn(t, s, dataDir, mine, "the ticket of this project", mineSession)
	return dataDir, mine, other, mineSession, otherSession
}

func TestChatStartsTheResumeOfTheAgent(t *testing.T) {
	dataDir := t.TempDir()
	ticketID, repo, session := chattableTicket(t, dataDir)
	record := useChat(t, "true")

	if _, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID)); err != nil {
		t.Fatal(err)
	}

	want := resumeArgv(session)
	if !slices.Equal(record.argv, want) {
		t.Errorf("argv = %v, want %v", record.argv, want)
	}
}

// dg ticket rerun reads this variable to confirm it runs inside dg ticket
// chat and to record the right PID on the run it starts.
func TestChatSetsItsPIDForRerun(t *testing.T) {
	dataDir := t.TempDir()
	ticketID, repo, _ := chattableTicket(t, dataDir)
	record := useChat(t, "true")

	if _, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID)); err != nil {
		t.Fatal(err)
	}

	want := strconv.Itoa(os.Getpid())
	if got := envValue(record.cmd.Env, run.ChatPIDEnvironment); got != want {
		t.Errorf("%s = %q, want %q", run.ChatPIDEnvironment, got, want)
	}
}

func TestChatRootAndGroupedInvocationsMatch(t *testing.T) {
	dataDir := t.TempDir()
	ticketID, repo, session := chattableTicket(t, dataDir)
	var records []started
	saved := chat
	chat = func(argv []string, dir string) *exec.Cmd {
		cmd := exec.Command("true")
		records = append(records, started{argv: argv, dir: dir, cmd: cmd})
		return cmd
	}
	t.Cleanup(func() { chat = saved })

	for _, args := range [][]string{
		{"chat", fmt.Sprint(ticketID)},
		{"ticket", "chat", fmt.Sprint(ticketID)},
	} {
		if _, err := runIn(t, dataDir, repo, args...); err != nil {
			t.Fatal(err)
		}
	}

	if len(records) != 2 {
		t.Fatalf("launches = %d, want 2", len(records))
	}
	wantArgv := resumeArgv(session)
	wantDir := run.WorktreePath(dataDir, ticketID)
	for i, record := range records {
		if !slices.Equal(record.argv, wantArgv) || record.dir != wantDir {
			t.Errorf("launch %d = (%v, %q), want (%v, %q)", i, record.argv, record.dir, wantArgv, wantDir)
		}
	}
	if !slices.Equal(records[0].cmd.Env, records[1].cmd.Env) {
		t.Errorf("root and grouped environments differ")
	}
}

// A failed supervisor leaves both the session and its worktree available. The
// agent can finish the work in dg chat and report its commit without dg chat
// creating a supervisor or another run.
func TestChatCanFinishAFailedTicketWithoutStartingAnotherRun(t *testing.T) {
	dataDir := t.TempDir()
	s, ticketID, repo, commit := runningChange(t, dataDir)
	const session = "session-of-the-failed-run"
	testfix.SetSession(t, s.DataDir(), ticketID, session)
	held, err := s.Run(ticketID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeStatus(ticketID, store.Failed); err != nil {
		t.Fatal(err)
	}
	if err := s.EndRun(held.ID, 1, nil); err != nil {
		t.Fatal(err)
	}
	worktree := run.WorktreePath(dataDir, ticketID)
	if err := os.MkdirAll(worktree, 0o700); err != nil {
		t.Fatal(err)
	}

	var record started
	saved := chat
	chat = func(argv []string, dir string) *exec.Cmd {
		record = started{argv: argv, dir: dir}
		cmd := exec.Command(testfix.DG(t), "finish", fmt.Sprint(ticketID), commit, "--data-dir", dataDir)
		cmd.Dir = dir
		return cmd
	}
	t.Cleanup(func() { chat = saved })

	if _, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID)); err != nil {
		t.Fatal(err)
	}

	if want := resumeArgv(session); !slices.Equal(record.argv, want) {
		t.Errorf("argv = %v, want %v", record.argv, want)
	}
	if record.dir != worktree {
		t.Errorf("directory = %q, want %q", record.dir, worktree)
	}
	afterRun, err := s.Run(ticketID)
	if err != nil {
		t.Fatal(err)
	}
	if afterRun.ID != held.ID {
		t.Errorf("latest run = %d, want the existing run %d", afterRun.ID, held.ID)
	}
	ticket, err := s.Ticket(ticketID)
	if err != nil {
		t.Fatal(err)
	}
	if ticket.Status != store.Ready {
		t.Errorf("status = %s, want ready", ticket.Status)
	}
	if ticket.Commit != commit {
		t.Errorf("commit_id = %q, want %q", ticket.Commit, commit)
	}
}

// Chat uses the agent that opened the session even after the default changes.
func TestChatStartsTheResumeOfTheRecordedAgent(t *testing.T) {
	dataDir := t.TempDir()
	ticketID, repo, session := chattableTicketWithAgent(t, dataDir, "codex")
	record := useChat(t, "true")

	if _, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID)); err != nil {
		t.Fatal(err)
	}

	cacheDir := run.ProjectCachePath(dataDir, testfix.ReadTicket(t, dataDir, ticketID).Project.ID)
	want := []string{"codex", "resume", "--sandbox", "workspace-write", "--add-dir", cacheDir, session}
	if !slices.Equal(record.argv, want) {
		t.Errorf("argv = %v, want %v", record.argv, want)
	}
}

func TestChatRestoresTheSelectedProjectsCacheContext(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "nondefault data with spaces")
	ticketID, _, session := chattableTicketWithAgent(t, dataDir, "codex")
	ticket := testfix.ReadTicket(t, dataDir, ticketID)
	cacheDir := run.ProjectCachePath(dataDir, ticket.Project.ID)
	if err := os.RemoveAll(cacheDir); err != nil {
		t.Fatal(err)
	}
	record := useChat(t, "true")

	// An explicit ID must use its stored project even when invoked elsewhere.
	if _, err := runIn(t, dataDir, testfix.Repo(t, repoBranch), "chat", fmt.Sprint(ticketID)); err != nil {
		t.Fatal(err)
	}

	want := []string{"codex", "resume", "--sandbox", "workspace-write", "--add-dir", cacheDir, session}
	if !slices.Equal(record.argv, want) {
		t.Errorf("argv = %v, want %v", record.argv, want)
	}
	if got := envValue(record.cmd.Env, run.ProjectCacheEnvironment); got != cacheDir {
		t.Errorf("%s = %q, want %q", run.ProjectCacheEnvironment, got, cacheDir)
	}
	if info, err := os.Stat(cacheDir); err != nil || !info.IsDir() {
		t.Errorf("project cache was not recreated at %q: %v", cacheDir, err)
	}
}

func TestChatReportsAProjectCacheSetupError(t *testing.T) {
	dataDir := t.TempDir()
	ticketID, repo, _ := chattableTicketWithAgent(t, dataDir, "codex")
	ticket := testfix.ReadTicket(t, dataDir, ticketID)
	cacheDir := run.ProjectCachePath(dataDir, ticket.Project.ID)
	if err := os.MkdirAll(filepath.Dir(cacheDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cacheDir, []byte("blocks the cache directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	record := useChat(t, "true")

	_, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID))
	if err == nil || !strings.Contains(err.Error(), "prepare the project cache") {
		t.Fatalf("error = %v, want a project cache setup error", err)
	}
	if record.argv != nil {
		t.Errorf("dg chat started %v after cache setup failed", record.argv)
	}
}

func envValue(environ []string, name string) string {
	prefix := name + "="
	for _, entry := range environ {
		if strings.HasPrefix(entry, prefix) {
			return strings.TrimPrefix(entry, prefix)
		}
	}
	return ""
}

// The registry supplies the resume command for an existing session.
func TestChatTakesTheResumeOfTheRegistry(t *testing.T) {
	dataDir := t.TempDir()
	ticketID, repo, session := chattableTicket(t, dataDir)
	s := testfix.OpenStore(t, dataDir)
	if err := s.SaveAgent(store.Agent{
		Name:   "claude",
		Argv:   []string{"claude-agent-acp"},
		Resume: []string{"my-claude", "--continue", "{session}"},
	}); err != nil {
		t.Fatal(err)
	}
	record := useChat(t, "true")

	if _, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID)); err != nil {
		t.Fatal(err)
	}

	want := []string{"my-claude", "--continue", session}
	if !slices.Equal(record.argv, want) {
		t.Errorf("argv = %v, want %v", record.argv, want)
	}
	ticket := testfix.ReadTicket(t, dataDir, ticketID)
	wantCache := run.ProjectCachePath(dataDir, ticket.Project.ID)
	if got := envValue(record.cmd.Env, run.ProjectCacheEnvironment); got != wantCache {
		t.Errorf("%s = %q, want %q", run.ProjectCacheEnvironment, got, wantCache)
	}
}

// Reject missing resume commands and commands that omit the session ID,
// naming the agent in the error.
func TestChatRefusesAnAgentWithNoResume(t *testing.T) {
	dataDir := t.TempDir()
	ticketID, repo, _ := chattableTicket(t, dataDir)
	s := testfix.OpenStore(t, dataDir)
	if err := s.SaveAgent(store.Agent{Name: "claude", Argv: []string{"claude-agent-acp"}}); err != nil {
		t.Fatal(err)
	}
	record := useChat(t, "true")

	_, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID))
	if err == nil {
		t.Fatal("dg chat started an agent that has no command that opens a session")
	}
	if !strings.Contains(err.Error(), "claude") {
		t.Errorf("error = %q, want the agent claude in it", err)
	}
	if record.argv != nil {
		t.Errorf("dg chat started %v, want nothing", record.argv)
	}
}

// Launch in the original worktree so the agent can find its session history.
func TestChatStartsInTheWorktreeOfTheTicket(t *testing.T) {
	dataDir := t.TempDir()
	ticketID, repo, _ := chattableTicket(t, dataDir)
	record := useChat(t, "true")

	if _, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID)); err != nil {
		t.Fatal(err)
	}

	if want := run.WorktreePath(dataDir, ticketID); record.dir != want {
		t.Errorf("directory = %q, want %q", record.dir, want)
	}
}

// Reject active sessions to avoid concurrent writers, and say what to wait for
// rather than name the process that holds the session.
func TestChatRefusesATicketThatIsRunning(t *testing.T) {
	dataDir := t.TempDir()
	s, ticketID, repo, _ := runningTicket(t, dataDir)
	testfix.SetSession(t, s.DataDir(), ticketID, "session-of-the-run")
	record := useChat(t, "true")

	_, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID))
	if err == nil {
		t.Fatal("dg chat started a session that a run holds")
	}
	want := fmt.Sprintf("ticket %d is running. Wait until the current process finishes and the ticket is ready.", ticketID)
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
	if record.argv != nil {
		t.Errorf("dg chat started %v, want nothing", record.argv)
	}
}

// Provide a worktree so the missing session is the only invalid condition.
func TestChatRefusesATicketWithNoSession(t *testing.T) {
	dataDir := t.TempDir()
	_, ticketID, repo := queuedTicket(t, dataDir)
	if err := os.MkdirAll(run.WorktreePath(dataDir, ticketID), 0o700); err != nil {
		t.Fatal(err)
	}
	record := useChat(t, "true")

	_, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID))
	if err == nil {
		t.Fatal("dg chat continued a ticket that has no session")
	}
	if want := "it has not run yet"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want %q in it", err, want)
	}
	if record.argv != nil {
		t.Errorf("dg chat started %v, want nothing", record.argv)
	}
}

// A run that failed during session setup left its reason in the log, so name
// that log rather than report a ticket that has never run.
func TestChatNamesTheLogOfARunThatOpenedNoSession(t *testing.T) {
	dataDir := t.TempDir()
	s, ticketID, repo := failedTicket(t, dataDir)
	if err := os.MkdirAll(run.WorktreePath(dataDir, ticketID), 0o700); err != nil {
		t.Fatal(err)
	}
	log := writeRunLog(t, dataDir, ticketID, "2026-10-27T16-53-44.689.log",
		"delegator: configure agent \"claude\": model \"model-v9\" is unavailable\n")
	held, err := s.Run(ticketID)
	if err != nil {
		t.Fatal(err)
	}
	record := useChat(t, "true")

	_, err = runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID))
	if err == nil {
		t.Fatal("dg chat continued a ticket whose run opened no session")
	}
	for _, want := range []string{
		fmt.Sprintf("run %d ended before the agent opened one", held.ID),
		"\nView the run log for more details: " + log,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want %q in it", err, want)
		}
	}
	if strings.Contains(err.Error(), "has not run yet") {
		t.Errorf("error = %q, and the ticket did run", err)
	}
	if record.argv != nil {
		t.Errorf("dg chat started %v, want nothing", record.argv)
	}
}

// Without a log there is nothing to name, and the run is still the fact worth
// reporting.
func TestChatReportsARunThatOpenedNoSessionAndLeftNoLog(t *testing.T) {
	dataDir := t.TempDir()
	s, ticketID, repo := failedTicket(t, dataDir)
	if err := os.MkdirAll(run.WorktreePath(dataDir, ticketID), 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := s.Run(ticketID)
	if err != nil {
		t.Fatal(err)
	}
	useChat(t, "true")

	_, err = runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID))
	if err == nil {
		t.Fatal("dg chat continued a ticket whose run opened no session")
	}
	if want := fmt.Sprintf("run %d ended before the agent opened one", held.ID); !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want %q in it", err, want)
	}
}

// Refuse a missing worktree rather than resume in an unrelated directory.
func TestChatRefusesATicketWithNoWorktree(t *testing.T) {
	dataDir := t.TempDir()
	ticketID, repo, _ := chattableTicket(t, dataDir)
	if err := os.RemoveAll(run.WorktreePath(dataDir, ticketID)); err != nil {
		t.Fatal(err)
	}
	record := useChat(t, "true")

	_, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID))
	if err == nil {
		t.Fatal("dg chat continued a session whose worktree is gone")
	}
	if record.argv != nil {
		t.Errorf("dg chat started %v, want nothing", record.argv)
	}
}

func TestChatGivesTheStatusOfTheProgramItStarted(t *testing.T) {
	dataDir := t.TempDir()
	ticketID, repo, _ := chattableTicket(t, dataDir)
	useChat(t, "false")

	_, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID))

	var exit ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("err = %v, want an ExitError", err)
	}
	if exit.Code != 1 {
		t.Errorf("code = %d, want 1", exit.Code)
	}
}

// Resume with the original worktree and inherited terminal streams.
func TestChatCmdTakesTheDirectoryAndTheTerminal(t *testing.T) {
	argv := []string{"agent", "--resume", "s-1"}

	cmd := chatCmd(argv, "/the/worktree")

	if !slices.Equal(cmd.Args, argv) {
		t.Errorf("args = %v, want %v", cmd.Args, argv)
	}
	if cmd.Dir != "/the/worktree" {
		t.Errorf("directory = %q, want %q", cmd.Dir, "/the/worktree")
	}
	if cmd.Stdin != os.Stdin || cmd.Stdout != os.Stdout || cmd.Stderr != os.Stderr {
		t.Error("the streams of the command are not the streams of the terminal")
	}
}

// Implicit chat follows ready position, not ID; finish the second-created
// ticket first.
func TestChatWithNoIDContinuesTheHeadOfReady(t *testing.T) {
	dataDir := t.TempDir()
	repo := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	record := useChat(t, "true")

	later := queuedIn(t, s, repo, "the ticket that finished last")
	head := chattableIn(t, s, dataDir, repo, "the ticket that finished first", "session-of-the-head")
	finishIn(t, s, later)
	assertReadyOrder(t, s, head, later)

	if _, err := runIn(t, dataDir, repo, "chat"); err != nil {
		t.Fatal(err)
	}

	want := resumeArgv("session-of-the-head")
	if !slices.Equal(record.argv, want) {
		t.Errorf("argv = %v, want the head %d resumed with %v", record.argv, head, want)
	}
}

// Implicit chat must stay within the requested project.
func TestChatWithNoIDSkipsAnotherProject(t *testing.T) {
	dataDir, mine, _, mineSession, _ := twoChattableProjects(t)
	record := useChat(t, "true")

	if _, err := runIn(t, dataDir, mine, "chat"); err != nil {
		t.Fatal(err)
	}

	want := resumeArgv(mineSession)
	if !slices.Equal(record.argv, want) {
		t.Errorf("argv = %v, want %v", record.argv, want)
	}
}

func TestChatWithNoIDInALinkedWorktreeFindsThePrimaryProject(t *testing.T) {
	dataDir := t.TempDir()
	primary, linked := linkedWorktree(t)
	s := testfix.OpenStore(t, dataDir)
	chattableIn(t, s, dataDir, primary, "the ticket of the primary project", "primary-session")
	record := useChat(t, "true")

	if _, err := runIn(t, dataDir, linked, "chat"); err != nil {
		t.Fatal(err)
	}

	want := resumeArgv("primary-session")
	if !slices.Equal(record.argv, want) {
		t.Errorf("argv = %v, want %v", record.argv, want)
	}
}

// Resolve relative --project paths from the command working directory.
func TestChatWithNoIDTakesTheProjectOfTheFlag(t *testing.T) {
	dataDir, mine, other, _, otherSession := twoChattableProjects(t)
	record := useChat(t, "true")

	relative, err := filepath.Rel(mine, other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runIn(t, dataDir, mine, "chat", "--project", relative); err != nil {
		t.Fatal(err)
	}

	want := resumeArgv(otherSession)
	if !slices.Equal(record.argv, want) {
		t.Errorf("argv = %v, want %v", record.argv, want)
	}
}

// Report no ready work in the requested project without opening another
// project's session.
func TestChatWithNoIDAndNoReadyTicket(t *testing.T) {
	dataDir := t.TempDir()
	mine := testfix.Repo(t, repoBranch)
	other := testfix.Repo(t, repoBranch)
	s := testfix.OpenStore(t, dataDir)
	record := useChat(t, "true")

	chattableIn(t, s, dataDir, other, "the ticket of the other project", "session-of-the-other-project")
	queuedIn(t, s, mine, "the ticket that waits for a run")

	_, err := runIn(t, dataDir, mine, "chat")
	if err == nil {
		t.Fatal("dg chat with no ready ticket continued a session")
	}
	if !strings.Contains(err.Error(), mine) {
		t.Errorf("err = %v, and it does not name the project %s", err, mine)
	}
	if record.argv != nil {
		t.Errorf("dg chat started %v, want nothing", record.argv)
	}
}

func TestChatWithNoIDOutsideAProject(t *testing.T) {
	record := useChat(t, "true")

	_, err := runIn(t, t.TempDir(), t.TempDir(), "chat")

	if !errors.Is(err, project.ErrNotARepository) {
		t.Fatalf("err = %v, want ErrNotARepository", err)
	}
	if record.argv != nil {
		t.Errorf("dg chat started %v, want nothing", record.argv)
	}
}

// A session without a run is corrupt state, not a reason to use config.
func TestChatRefusesSessionWithoutRun(t *testing.T) {
	dataDir := t.TempDir()
	s := testfix.OpenStore(t, dataDir)
	repo := testfix.Repo(t, repoBranch)
	id := queuedIn(t, s, repo, "session without run")
	testfix.SetSession(t, s.DataDir(), id, "orphan-session")
	if err := os.MkdirAll(run.WorktreePath(dataDir, id), 0o700); err != nil {
		t.Fatal(err)
	}
	record := useChat(t, "true")
	_, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(id))
	if !errors.Is(err, store.ErrNoRun) {
		t.Fatalf("error = %v, want ErrNoRun", err)
	}
	if record.argv != nil {
		t.Errorf("started %v, want nothing", record.argv)
	}
}

func saveAgentResume(t *testing.T, s *store.Store, name string, resume []string) {
	t.Helper()
	if err := s.SaveAgent(store.Agent{
		Name:   name,
		Argv:   []string{name + "-acp"},
		Resume: resume,
	}); err != nil {
		t.Fatal(err)
	}
}

func recordRunModel(t *testing.T, s *store.Store, ticketID int64, session, model string) {
	t.Helper()
	r, err := s.Run(ticketID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordSession(r.ID, session, model); err != nil {
		t.Fatal(err)
	}
}

func TestChatExpandsRecordedModel(t *testing.T) {
	tests := []struct {
		name   string
		resume []string
		want   func(session string) []string
	}{
		{
			name:   "standalone placeholder",
			resume: []string{"my-claude", "--resume", "{session}", "--model", "{model}"},
			want: func(session string) []string {
				return []string{"my-claude", "--resume", session, "--model", "model-v1"}
			},
		},
		{
			name:   "inline placeholder",
			resume: []string{"my-claude", "--resume={session}", "--model={model}"},
			want:   func(session string) []string { return []string{"my-claude", "--resume=" + session, "--model=model-v1"} },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			ticketID, repo, session := chattableTicket(t, dataDir)
			s := testfix.OpenStore(t, dataDir)
			saveAgentResume(t, s, "claude", tc.resume)
			recordRunModel(t, s, ticketID, session, "model-v1")
			record := useChat(t, "true")

			if _, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID)); err != nil {
				t.Fatal(err)
			}

			want := tc.want(session)
			if !slices.Equal(record.argv, want) {
				t.Errorf("argv = %v, want %v", record.argv, want)
			}
		})
	}
}

func TestChatModelFlagOverridesRecordedModel(t *testing.T) {
	tests := []struct {
		name   string
		resume []string
		want   func(session string) []string
	}{
		{
			name:   "standalone placeholder",
			resume: []string{"my-claude", "--resume", "{session}", "--model", "{model}"},
			want: func(session string) []string {
				return []string{"my-claude", "--resume", session, "--model", "model-v2"}
			},
		},
		{
			name:   "inline placeholder",
			resume: []string{"my-claude", "--resume={session}", "--model={model}"},
			want:   func(session string) []string { return []string{"my-claude", "--resume=" + session, "--model=model-v2"} },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			ticketID, repo, session := chattableTicket(t, dataDir)
			s := testfix.OpenStore(t, dataDir)
			saveAgentResume(t, s, "claude", tc.resume)
			recordRunModel(t, s, ticketID, session, "model-v1")
			record := useChat(t, "true")

			if _, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID), "--model", "model-v2"); err != nil {
				t.Fatal(err)
			}

			want := tc.want(session)
			if !slices.Equal(record.argv, want) {
				t.Errorf("argv = %v, want %v", record.argv, want)
			}
		})
	}
}

func TestChatOmitsModelPlaceholderWhenModelIsEmpty(t *testing.T) {
	tests := []struct {
		name    string
		resume  []string
		session string
		want    []string
	}{
		{
			name:   "long flag and standalone placeholder",
			resume: []string{"my-claude", "--resume", "{session}", "--model", "{model}"},
			want:   []string{"my-claude", "--resume", "session-of-the-run"},
		},
		{
			name:   "short flag and standalone placeholder",
			resume: []string{"my-claude", "-m", "{model}", "--resume", "{session}"},
			want:   []string{"my-claude", "--resume", "session-of-the-run"},
		},
		{
			name:   "inline flag placeholder",
			resume: []string{"my-claude", "--model={model}", "--resume={session}"},
			want:   []string{"my-claude", "--resume=session-of-the-run"},
		},
		{
			name:    "standalone placeholder after non-flag token",
			resume:  []string{"my-claude", "--resume", "{session}", "{model}"},
			session: "-session-starting-with-dash",
			want:    []string{"my-claude", "--resume", "-session-starting-with-dash"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			ticketID, repo, session := chattableTicket(t, dataDir)
			s := testfix.OpenStore(t, dataDir)
			saveAgentResume(t, s, "claude", tc.resume)
			if tc.session != "" {
				session = tc.session
			}
			recordRunModel(t, s, ticketID, session, "")
			record := useChat(t, "true")

			if _, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID)); err != nil {
				t.Fatal(err)
			}

			if !slices.Equal(record.argv, tc.want) {
				t.Errorf("argv = %v, want %v", record.argv, tc.want)
			}
		})
	}
}

func TestChatRejectsEmptyModelFlag(t *testing.T) {
	dataDir := t.TempDir()
	ticketID, repo, _ := chattableTicket(t, dataDir)
	record := useChat(t, "true")

	_, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID), "--model", "")
	if err == nil {
		t.Fatal("dg chat accepted an empty --model")
	}
	if !strings.Contains(err.Error(), "--model") {
		t.Errorf("error = %q, want --model in it", err)
	}
	if record.argv != nil {
		t.Errorf("started %v, want nothing", record.argv)
	}
}

func TestChatRefusesModelFlagWithoutPlaceholder(t *testing.T) {
	dataDir := t.TempDir()
	ticketID, repo, session := chattableTicketWithAgent(t, dataDir, "opencode")
	s := testfix.OpenStore(t, dataDir)
	recordRunModel(t, s, ticketID, session, "model-v1")
	record := useChat(t, "true")

	_, err := runIn(t, dataDir, repo, "chat", fmt.Sprint(ticketID), "--model", "model-v2")
	if err == nil {
		t.Fatal("dg chat accepted --model for an agent without {model} in resume_argv")
	}
	if !strings.Contains(err.Error(), "opencode") || !strings.Contains(err.Error(), "--model") {
		t.Errorf("error = %q, want agent name and --model in it", err)
	}
	if record.argv != nil {
		t.Errorf("started %v, want nothing", record.argv)
	}
	ticket := testfix.ReadTicket(t, dataDir, ticketID)
	cacheDir := run.ProjectCachePath(dataDir, ticket.Project.ID)
	if _, statErr := os.Stat(cacheDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("project cache %s exists after refusal (stat err: %v)", cacheDir, statErr)
	}
}
