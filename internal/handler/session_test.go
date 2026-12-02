package handler

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/alcubie/delegator/internal/connector"
)

// syncBuffer collects the writes of more than one goroutine. A session's
// writer takes both the agent's stderr and the connection's diagnostics.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// start opens a stub session with test cleanup and returns its request record
// and stderr.
func start(t *testing.T, cwd string) (*Session, string, *syncBuffer) {
	t.Helper()
	return startPolicy(t, cwd, Policy{}, stubFullOptions, stubTurnPermissions)
}

// startPolicy opens a session on the stub agent that answers by the policy,
// offers one of the sets of permission options and takes one of the turns.
func startPolicy(t *testing.T, cwd string, policy Policy, options, turn string) (*Session, string, *syncBuffer) {
	return startConfigured(t, cwd, policy, options, turn, SessionOptions{})
}

// startConfigured is startPolicy with the workspace roots and process
// environment the client gives the session.
func startConfigured(
	t *testing.T,
	cwd string,
	policy Policy,
	options, turn string,
	sessionOptions SessionOptions,
) (*Session, string, *syncBuffer) {
	t.Helper()
	name, argv, record := stubLaunch(t, options, turn, stubLoads)
	var stderr syncBuffer
	s, err := Start(t.Context(), name, argv, policy, cwd, sessionOptions, &stderr)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, record, &stderr
}

// prompt sends a turn that requests two permissions, returning recorded
// decisions and session events.
func prompt(t *testing.T, policy Policy, options string) ([]string, []Event) {
	t.Helper()
	s, record, _ := startPolicy(t, t.TempDir(), policy, options, stubTurnPermissions)
	if _, err := s.conn.Prompt(t.Context(), acp.PromptRequest{
		SessionId: s.id,
		Prompt:    []acp.ContentBlock{acp.TextBlock("do the work")},
	}); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	return readRecord(t, record).Decisions, drain(t, s, stubPermissions)
}

// drain consumes buffered events and fails if an expected event is missing.
func drain(t *testing.T, s *Session, want int) []Event {
	t.Helper()
	var got []Event
	for len(got) < want {
		select {
		case e := <-s.events:
			got = append(got, e)
		case <-time.After(5 * time.Second):
			t.Fatalf("the session kept %d events, and the test wants %d: %+v", len(got), want, got)
		}
	}
	return got
}

// waitFor fails unless the writer holds want before the deadline. The SDK
// writes a diagnostic from its own goroutine, so one read can be too early.
func waitFor(t *testing.T, w *syncBuffer, want string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if strings.Contains(w.String(), want) {
			return
		}
	}
	t.Errorf("the writer holds %q, and the connection should report %q", w.String(), want)
}

func TestStartOpensTheSessionTheAgentIssued(t *testing.T) {
	s, _, _ := start(t, t.TempDir())
	if s.ID() != stubSessionID {
		t.Errorf("ID() = %q, and the agent issued %q", s.ID(), stubSessionID)
	}
}

func TestStartAsksForFilesAndNotForATerminal(t *testing.T) {
	_, record, _ := start(t, t.TempDir())
	r := readRecord(t, record)
	if !r.Fs.ReadTextFile || !r.Fs.WriteTextFile {
		t.Errorf("the agent was offered fs %+v, and it wants both", r.Fs)
	}
	if r.Terminal {
		t.Error("the agent was offered a terminal, and the client serves none")
	}
}

func TestStartOpensTheSessionInTheDirectory(t *testing.T) {
	dir := t.TempDir()
	_, record, _ := start(t, dir)
	if got := readRecord(t, record).Cwd; got != dir {
		t.Errorf("the session cwd is %q, and the directory is %q", got, dir)
	}
}

func TestStartPassesAdditionalDirectoriesAndEnvironment(t *testing.T) {
	directories := []string{filepath.Join(t.TempDir(), "project cache")}
	t.Setenv(stubEnvironmentName, "the inherited value")
	_, record, _ := startConfigured(t, t.TempDir(), Policy{}, stubFullOptions, stubTurnPermissions, SessionOptions{
		AdditionalDirectories: directories,
		Environment:           []string{stubEnvironmentName + "=the session value"},
	})
	r := readRecord(t, record)
	if !slices.Equal(r.AdditionalDirectories, directories) {
		t.Errorf("additional directories = %v, want %v", r.AdditionalDirectories, directories)
	}
	if r.Environment != "the session value" {
		t.Errorf("environment = %q, want the session value", r.Environment)
	}
}

func TestCloseEndsTheAgent(t *testing.T) {
	s, _, stderr := start(t, t.TempDir())
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.cmd.Process.Signal(os.Interrupt); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("the agent answered a signal after Close with %v, and it should be done", err)
	}
	if !strings.Contains(stderr.String(), stubHello) {
		t.Errorf("the agent's stderr is %q, and it wrote %q", stderr.String(), stubHello)
	}
}

func TestCloseReportsTheConnectionOnTheWriterTheCallerGave(t *testing.T) {
	s, _, stderr := start(t, t.TempDir())
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitFor(t, stderr, "connection closed")
}

func TestStartNamesACommandThatIsNotThere(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-agent")
	_, err := Start(t.Context(), "stub", []string{missing}, Policy{}, t.TempDir(), SessionOptions{}, io.Discard)
	if err == nil {
		t.Fatal("Start found an agent that is not there")
	}
	if !strings.Contains(err.Error(), "no-such-agent") {
		t.Errorf("the error is %v, and it does not name the command", err)
	}
}

func TestStartRefusesAnAgentWithNoCommand(t *testing.T) {
	_, err := Start(t.Context(), "empty", nil, Policy{}, t.TempDir(), SessionOptions{}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("Start of an agent with no command gave %v, and the error should name the agent", err)
	}
}

func TestAllowKindsAllowsTheKindAndRejectsTheRest(t *testing.T) {
	decisions, events := prompt(t, AllowKinds(acp.ToolKindEdit), stubFullOptions)
	want := []string{stubAllowOnce, stubRejectOnce}
	if len(decisions) != 2 || decisions[0] != want[0] || decisions[1] != want[1] {
		t.Errorf("the agent was answered %v, want %v", decisions, want)
	}
	wantEvents := []Event{
		{Type: TypePermission, Tool: stubEditTitle, Kind: string(acp.ToolKindEdit), Status: StatusAllowed},
		{Type: TypePermission, Tool: stubExecuteTitle, Kind: string(acp.ToolKindExecute), Status: StatusRejected},
	}
	for i, want := range wantEvents {
		if events[i] != want {
			t.Errorf("event %d is %+v, want %+v", i, events[i], want)
		}
	}
}

func TestDenyRejectsEveryRequest(t *testing.T) {
	decisions, events := prompt(t, Deny(), stubFullOptions)
	for i, got := range decisions {
		if got != stubRejectOnce {
			t.Errorf("request %d was answered %q, want %q", i, got, stubRejectOnce)
		}
		if events[i].Status != StatusRejected {
			t.Errorf("event %d is %+v, want it rejected", i, events[i])
		}
	}
}

func TestAllowAllTakesTheOptionThatAllowsAlwaysWhenItIsTheOnlyOne(t *testing.T) {
	decisions, events := prompt(t, AllowAll(), stubAlwaysOptions)
	for i, got := range decisions {
		if got != stubAllowAlways {
			t.Errorf("request %d was answered %q, want %q", i, got, stubAllowAlways)
		}
		if events[i].Status != StatusAllowed {
			t.Errorf("event %d is %+v, want it allowed", i, events[i])
		}
	}
}

func TestStartRunsABareCommandFromTheConnectorsDirectory(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	dir, err := connector.Dir()
	if err != nil {
		t.Fatal(err)
	}
	link := connector.ExecutablePath(dir, "stub-connector", runtime.GOOS)
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	name, argv, _ := stubLaunch(t, "", stubTurnPermissions, stubLoads)
	if err := os.Symlink(argv[0], link); err != nil {
		t.Fatal(err)
	}
	argv[0] = "stub-connector"
	var stderr syncBuffer
	s, err := Start(t.Context(), name, argv, AllowAll(), t.TempDir(), SessionOptions{}, &stderr)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	_ = s.Close()
}
