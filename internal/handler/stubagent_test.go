package handler

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	acp "github.com/coder/acp-go-sdk"
)

// The stub runs the ACP SDK agent side in a subprocess of the test binary. It
// records client requests in a file so tests can inspect them without owning
// the protocol pipes.
const (
	stubSessionID       = "sess-stub"
	stubHello           = "stub agent started"
	stubEnvironmentName = "DELEGATOR_HANDLER_TEST_ENV"
)

// Permission sets put persistent options before one-time options. This
// distinguishes the client's narrower preference from simply taking the first
// match.
const (
	stubFullOptions   = "full"
	stubAlwaysOptions = "always"
)

// Prompt behaviors selected by the stub command arguments.
const (
	stubTurnPermissions = "permissions" // ask for two permissions and end the turn
	stubTurnUpdates     = "updates"     // send one update of every kind and end the turn
	stubTurnHang        = "hang"        // send one chunk and wait to be cancelled
	stubTurnHangFirst   = "hang-first"  // hang on the first prompt, then send updates and end the turn
	stubTurnError       = "error"       // fail the turn
)

// Load behaviors selected by arguments. Even when load support is advertised
// as false, the stub can answer, allowing tests to detect clients that ignore
// capabilities.
const (
	stubLoads     = "loads"      // load with short replay
	stubLoadsLong = "loads-long" // replay beyond buffer capacity
	stubNoLoad    = "no-load"    // advertise no load support
)

// Short history replayed on session load.
const (
	stubReplayFirst  = "the session said this before"
	stubReplaySecond = "and then it said this"
)

// stubLongHistory exceeds the client event buffer to exercise concurrent
// replay draining.
const stubLongHistory = 3 * eventRoom

// stubHistoryLine is numbered per update so tests can check replay order and
// count.
func stubHistoryLine(i int) string { return fmt.Sprintf("history line %d", i) }

// The multiline command checks that tool summaries use only the first line.
const (
	stubThought     = "the tests come first"
	stubReadTitle   = "Read internal/cli/run.go"
	stubReadPath    = "/repo/internal/cli/run.go"
	stubCommand     = "go test ./internal/handler\nmake check"
	stubCommandLine = "go test ./internal/handler…"
	stubFailure     = "the stub agent has no model"
)

// Omit agent name and session ID from the stub error so tests verify that the
// handler supplies that context.
const stubUnknownSession = "there is no session of that id"

// Permission option IDs; stubCancelled records a request with no selected
// option.
const (
	stubAllowOnce    = "allow-once"
	stubAllowAlways  = "allow-always"
	stubRejectOnce   = "reject-once"
	stubRejectAlways = "reject-always"
	stubCancelled    = "cancelled"
	stubEditTitle    = "Edit internal/cli/run.go"
	stubExecuteTitle = "Run the tests"
	stubPermissions  = 2 // permission requests per prompt
)

// stubRecord captures initialization capabilities, session directory, and
// permission decisions in request order.
type stubRecord struct {
	ModelRequests         []acp.SetSessionConfigOptionRequest `json:"modelRequests"`
	Fs                    acp.FileSystemCapabilities          `json:"fs"`
	Terminal              bool                                `json:"terminal"`
	Cwd                   string                              `json:"cwd"`
	AdditionalDirectories []string                            `json:"additionalDirectories"`
	Environment           string                              `json:"environment"`
	Path                  string                              `json:"path"`
	Decisions             []string                            `json:"decisions"`
}

// stubLaunch returns the configured stub command and its record path.
func stubLaunch(t *testing.T, options, turn, loading string) (string, []string, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	record := filepath.Join(t.TempDir(), "record.json")
	argv := []string{self, "-test.run=TestStubAgent", "stub", record, options, turn, loading}
	return "stub", argv, record
}

// readRecord reads what the stub agent wrote.
func readRecord(t *testing.T, path string) stubRecord {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the stub agent recorded nothing: %v", err)
	}
	var r stubRecord
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("the record is not JSON: %v", err)
	}
	return r
}

// TestStubAgent serves only in subprocesses marked by stubLaunch arguments;
// ordinary test runs skip it.
func TestStubAgent(t *testing.T) {
	args := flag.Args()
	if len(args) != 5 || args[0] != "stub" {
		t.Skip("this run is not the stub agent")
	}
	fmt.Fprintln(os.Stderr, stubHello)
	agent := &stubAgent{record: args[1], options: args[2], turn: args[3], loading: args[4]}
	conn := acp.NewAgentSideConnection(agent, os.Stdout, os.Stdin)
	agent.conn = conn
	<-conn.Done()
	os.Exit(0)
}

type stubAgent struct {
	modelRequests []acp.SetSessionConfigOptionRequest
	record        string
	options       string
	turn          string
	loading       string
	conn          *acp.AgentSideConnection
	fs            acp.FileSystemCapabilities
	term          bool
	cwd           string
	directories   []string
	decisions     []string
	prompts       atomic.Int32
}

var (
	_ acp.Agent       = (*stubAgent)(nil)
	_ acp.AgentLoader = (*stubAgent)(nil)
)

func (a *stubAgent) Initialize(_ context.Context, p acp.InitializeRequest) (acp.InitializeResponse, error) {
	a.fs, a.term = p.ClientCapabilities.Fs, p.ClientCapabilities.Terminal
	return acp.InitializeResponse{
		ProtocolVersion:   acp.ProtocolVersionNumber,
		AgentCapabilities: acp.AgentCapabilities{LoadSession: a.loading != stubNoLoad},
	}, nil
}

func (a *stubAgent) NewSession(_ context.Context, p acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	a.cwd, a.directories = p.Cwd, p.AdditionalDirectories
	if err := a.write(); err != nil {
		return acp.NewSessionResponse{}, err
	}
	return acp.NewSessionResponse{SessionId: acp.SessionId(stubSessionID), ConfigOptions: a.modelOptions()}, nil
}

// LoadSession records the requested directory, rejects unknown IDs, and
// replays history before replying. An empty record proves the client rejected
// unsupported loading before sending the request.
func (a *stubAgent) LoadSession(ctx context.Context, p acp.LoadSessionRequest) (acp.LoadSessionResponse, error) {
	a.cwd, a.directories = p.Cwd, p.AdditionalDirectories
	if err := a.write(); err != nil {
		return acp.LoadSessionResponse{}, err
	}
	if string(p.SessionId) != stubSessionID {
		return acp.LoadSessionResponse{}, errors.New(stubUnknownSession)
	}
	for _, text := range a.history() {
		u := acp.UpdateAgentMessageText(text)
		if err := a.conn.SessionUpdate(ctx, acp.SessionNotification{SessionId: p.SessionId, Update: u}); err != nil {
			return acp.LoadSessionResponse{}, err
		}
	}
	return acp.LoadSessionResponse{ConfigOptions: a.modelOptions()}, nil
}

// history replays either two updates or a history larger than the event
// buffer.
func (a *stubAgent) history() []string {
	if a.loading != stubLoadsLong {
		return []string{stubReplayFirst, stubReplaySecond}
	}
	lines := make([]string, 0, stubLongHistory)
	for i := range stubLongHistory {
		lines = append(lines, stubHistoryLine(i))
	}
	return lines
}

// Prompt takes the turn the stub agent was started with.
func (a *stubAgent) Prompt(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
	switch a.turn {
	case stubTurnPermissions:
		return a.permissions(ctx, p)
	case stubTurnUpdates:
		return a.updates(ctx, p)
	case stubTurnHang:
		return a.hang(ctx, p)
	case stubTurnHangFirst:
		if a.prompts.Add(1) == 1 {
			return a.hang(ctx, p)
		}
		return a.updates(ctx, p)
	case stubTurnError:
		return acp.PromptResponse{}, errors.New(stubFailure)
	}
	return acp.PromptResponse{}, fmt.Errorf("the stub agent has no turn %q", a.turn)
}

// permissions requests edit and execute access, recording answers before
// replying so tests can inspect them as soon as Prompt returns.
func (a *stubAgent) permissions(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
	for _, ask := range []struct {
		id    string
		kind  acp.ToolKind
		title string
	}{
		{"call-1", acp.ToolKindEdit, stubEditTitle},
		{"call-2", acp.ToolKindExecute, stubExecuteTitle},
	} {
		r, err := a.conn.RequestPermission(ctx, acp.RequestPermissionRequest{
			SessionId: p.SessionId,
			ToolCall: acp.ToolCallUpdate{
				ToolCallId: acp.ToolCallId(ask.id),
				Kind:       acp.Ptr(ask.kind),
				Title:      acp.Ptr(ask.title),
			},
			Options: a.permissionOptions(),
		})
		if err != nil {
			return acp.PromptResponse{}, err
		}
		decision := stubCancelled
		if r.Outcome.Selected != nil {
			decision = string(r.Outcome.Selected.OptionId)
		}
		a.decisions = append(a.decisions, decision)
	}
	if err := a.write(); err != nil {
		return acp.PromptResponse{}, err
	}
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}

// updates sends all mapped update kinds and an unsupported plan. Echoing the
// prompt first distinguishes events in concurrent-prompt tests.
func (a *stubAgent) updates(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
	for _, u := range []acp.SessionUpdate{
		acp.UpdateAgentMessageText(promptText(p)),
		acp.UpdateAgentThoughtText(stubThought),
		acp.StartToolCall("call-1", stubReadTitle,
			acp.WithStartKind(acp.ToolKindRead),
			acp.WithStartStatus(acp.ToolCallStatusPending),
			acp.WithStartLocations([]acp.ToolCallLocation{{Path: stubReadPath}})),
		acp.UpdateToolCall("call-1", acp.WithUpdateStatus(acp.ToolCallStatusInProgress)),
		acp.UpdatePlan(acp.PlanEntry{
			Content:  "run the tests",
			Priority: acp.PlanEntryPriorityMedium,
			Status:   acp.PlanEntryStatusInProgress,
		}),
		acp.StartToolCall("call-2", stubExecuteTitle,
			acp.WithStartKind(acp.ToolKindExecute),
			acp.WithStartStatus(acp.ToolCallStatusPending),
			acp.WithStartRawInput(map[string]any{"command": stubCommand})),
	} {
		if err := a.conn.SessionUpdate(ctx, acp.SessionNotification{SessionId: p.SessionId, Update: u}); err != nil {
			return acp.PromptResponse{}, err
		}
	}
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}

// hang sends a marker chunk and waits for cancellation, ensuring the test
// cancels an active turn.
func (a *stubAgent) hang(ctx context.Context, p acp.PromptRequest) (acp.PromptResponse, error) {
	u := acp.UpdateAgentMessageText(promptText(p))
	if err := a.conn.SessionUpdate(ctx, acp.SessionNotification{SessionId: p.SessionId, Update: u}); err != nil {
		return acp.PromptResponse{}, err
	}
	<-ctx.Done()
	return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, nil
}

// promptText is the text of the first block of a prompt, which is all that
// the handler sends.
func promptText(p acp.PromptRequest) string {
	if len(p.Prompt) == 0 || p.Prompt[0].Text == nil {
		return ""
	}
	return p.Prompt[0].Text.Text
}

// permissionOptions gives the set of options the stub was started with.
func (a *stubAgent) permissionOptions() []acp.PermissionOption {
	if a.options == stubAlwaysOptions {
		return []acp.PermissionOption{
			{Kind: acp.PermissionOptionKindAllowAlways, Name: "Always allow", OptionId: stubAllowAlways},
		}
	}
	return []acp.PermissionOption{
		{Kind: acp.PermissionOptionKindAllowAlways, Name: "Always allow", OptionId: stubAllowAlways},
		{Kind: acp.PermissionOptionKindAllowOnce, Name: "Allow", OptionId: stubAllowOnce},
		{Kind: acp.PermissionOptionKindRejectAlways, Name: "Always reject", OptionId: stubRejectAlways},
		{Kind: acp.PermissionOptionKindRejectOnce, Name: "Reject", OptionId: stubRejectOnce},
	}
}

// write puts everything the stub agent has seen into its record file.
func (a *stubAgent) write() error {
	b, err := json.Marshal(stubRecord{
		ModelRequests:         a.modelRequests,
		Fs:                    a.fs,
		Terminal:              a.term,
		Cwd:                   a.cwd,
		AdditionalDirectories: a.directories,
		Environment:           os.Getenv(stubEnvironmentName),
		Path:                  os.Getenv("PATH"),
		Decisions:             a.decisions,
	})
	if err != nil {
		return err
	}
	return os.WriteFile(a.record, b, 0o644)
}

func (a *stubAgent) Authenticate(context.Context, acp.AuthenticateRequest) (acp.AuthenticateResponse, error) {
	return acp.AuthenticateResponse{}, nil
}
func (a *stubAgent) Logout(context.Context, acp.LogoutRequest) (acp.LogoutResponse, error) {
	return acp.LogoutResponse{}, nil
}
func (a *stubAgent) Cancel(context.Context, acp.CancelNotification) error { return nil }
func (a *stubAgent) CloseSession(context.Context, acp.CloseSessionRequest) (acp.CloseSessionResponse, error) {
	return acp.CloseSessionResponse{}, nil
}
func (a *stubAgent) ListSessions(context.Context, acp.ListSessionsRequest) (acp.ListSessionsResponse, error) {
	return acp.ListSessionsResponse{}, nil
}
func (a *stubAgent) ResumeSession(context.Context, acp.ResumeSessionRequest) (acp.ResumeSessionResponse, error) {
	return acp.ResumeSessionResponse{}, nil
}
func (a *stubAgent) SetSessionConfigOption(
	_ context.Context,
	p acp.SetSessionConfigOptionRequest,
) (acp.SetSessionConfigOptionResponse, error) {
	a.modelRequests = append(a.modelRequests, p)
	if err := a.write(); err != nil {
		return acp.SetSessionConfigOptionResponse{}, err
	}
	if a.options == "model-rejected" {
		return acp.SetSessionConfigOptionResponse{}, errors.New("model rejected")
	}
	options := a.modelOptions()
	if a.options != "model-unconfirmed" {
		options[0].Select.CurrentValue = p.ValueId.Value
	}
	return acp.SetSessionConfigOptionResponse{ConfigOptions: options}, nil
}

func (a *stubAgent) modelOptions() []acp.SessionConfigOption {
	if a.options != "model-flat" && a.options != "model-grouped" && a.options != "model-no-category" &&
		a.options != "model-rejected" && a.options != "model-unconfirmed" {
		return nil
	}
	values := acp.SessionConfigSelectOptionsUngrouped{
		{Value: "model-v1", Name: "First"}, {Value: "model-v2", Name: "Second"},
	}
	option := &acp.SessionConfigOptionSelect{
		Id: "agent-model", Name: "Model", Type: "select",
		Category: acp.Ptr(acp.SessionConfigOptionCategoryModel), CurrentValue: "model-v1",
		Options: acp.SessionConfigSelectOptions{Ungrouped: &values},
	}
	if a.options == "model-no-category" {
		option.Id, option.Category = "model", nil
	}
	if a.options == "model-grouped" {
		option.Options = acp.SessionConfigSelectOptions{Grouped: acp.Ptr(acp.SessionConfigSelectOptionsGrouped{
			{Group: "models", Name: "Models", Options: values},
		})}
	}
	return []acp.SessionConfigOption{{Select: option}}
}
func (a *stubAgent) SetSessionMode(context.Context, acp.SetSessionModeRequest) (acp.SetSessionModeResponse, error) {
	return acp.SetSessionModeResponse{}, nil
}
