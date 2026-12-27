package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/alcubie/delegator/internal/config"
	"github.com/alcubie/delegator/internal/connector"
	"github.com/alcubie/delegator/internal/store"
)

type initOptions struct {
	agent     string
	telemetry *bool
}

type adapterSpec struct {
	CLI        string
	Executable string
	Package    string
}

var adapterSpecs = map[string]adapterSpec{
	"claude": {CLI: "claude", Executable: "claude-agent-acp", Package: "@agentclientprotocol/claude-agent-acp"},
	"codex":  {CLI: "codex", Executable: "codex-acp", Package: "@agentclientprotocol/codex-acp"},
}

type initAgentChoice struct {
	Agent        store.Agent
	Adapter      adapterSpec
	NeedsAdapter bool
}

type adapterInstaller func(*cobra.Command, adapterSpec) error

// initCommand guides a person through the minimum choice needed before they
// add work: which registered agent executes their tickets.
func initCommand(dataDir *string, cfg *config.Config) *cobra.Command {
	var options initOptions
	var telemetry bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Set up Alcubi Delegator for a first run.",
		Long: "Discover installed agents, select or configure the default agent, and explain " +
			"how to view the inbox and create the first ticket.",
		Example: `  dg init
  dg init --agent codex`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("telemetry") {
				options.telemetry = &telemetry
			}
			selector := agentSelectorFor(cmd.InOrStdin(), cmd.OutOrStdout())
			return withStore(*dataDir, cfg, func(s *store.Store) error {
				return runInit(cmd, s, cfg, options, selector, runAdapterInstaller)
			})
		},
	}
	cmd.Flags().StringVar(&options.agent, "agent", "",
		"select this available registered agent as the default without prompting")
	cmd.Flags().BoolVar(&telemetry, "telemetry", false, "submit a usage-data sharing choice (`true|false`)")
	cmd.Flags().Lookup("telemetry").NoOptDefVal = ""
	return rpcOperationCommand("init", cmd)
}

type initPrompter struct {
	lines *bufio.Scanner
	out   io.Writer
}

func newInitPrompter(in io.Reader, out io.Writer) *initPrompter {
	return &initPrompter{lines: bufio.NewScanner(in), out: out}
}

// line reads one answer. End of input means the person declined the rest of
// onboarding, rather than turning a closed terminal into an unsafe default.
func (p *initPrompter) line(prompt string) (string, bool, error) {
	fmt.Fprint(p.out, prompt)
	if !p.lines.Scan() {
		if err := p.lines.Err(); err != nil {
			return "", false, err
		}
		fmt.Fprintln(p.out)
		return "", false, nil
	}
	return strings.TrimSpace(p.lines.Text()), true, nil
}

func (p *initPrompter) confirm(prompt string) (bool, error) {
	for {
		answer, read, err := p.line(prompt + " [Y/n] ")
		if err != nil || !read {
			return false, err
		}
		switch strings.ToLower(answer) {
		case "", "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		default:
			fmt.Fprintln(p.out, "Please answer yes or no.")
		}
	}
}

func discoverInitAgents(agents []store.Agent) []initAgentChoice {
	choices := make([]initAgentChoice, 0, len(agents))
	for _, agent := range agents {
		if _, err := agentExecutable(agent); err == nil {
			choices = append(choices, initAgentChoice{Agent: agent})
			continue
		}
		if spec, installable := installableAdapter(agent); installable {
			choices = append(choices, initAgentChoice{Agent: agent, Adapter: spec, NeedsAdapter: true})
		}
	}
	return choices
}

// installableAdapter reports the adapter that a missing agent command needs
// when the agent's own CLI is installed, which is when dg init offers it.
func installableAdapter(agent store.Agent) (adapterSpec, bool) {
	spec, known := adapterSpecs[agent.Name]
	if !known {
		return adapterSpec{}, false
	}
	if _, err := agentExecutable(agent); err == nil {
		return adapterSpec{}, false
	}
	if _, err := exec.LookPath(spec.CLI); err != nil {
		return adapterSpec{}, false
	}
	return spec, true
}

func displayAgentName(name string) string {
	switch name {
	case "antigravity":
		return "Antigravity"
	case "claude":
		return "Claude"
	case "codex":
		return "Codex"
	case "cursor":
		return "Cursor Agent"
	case "gemini":
		return "Gemini"
	case "github-copilot":
		return "GitHub Copilot"
	case "goose":
		return "Goose"
	case "opencode":
		return "OpenCode"
	case "pi":
		return "Pi"
	default:
		return name
	}
}

func choiceLabels(choices []initAgentChoice, current string) ([]string, int) {
	labels := make([]string, len(choices))
	selected := 0
	for i, choice := range choices {
		label := displayAgentName(choice.Agent.Name)
		if choice.Agent.Name == current {
			label += " (current)"
			selected = i
		}
		labels[i] = label
	}
	return labels, selected
}

func choiceNamed(choices []initAgentChoice, name string) (initAgentChoice, bool) {
	for _, choice := range choices {
		if choice.Agent.Name == name {
			return choice, true
		}
	}
	return initAgentChoice{}, false
}

func runInit(
	cmd *cobra.Command, s *store.Store, cfg *config.Config, options initOptions, selector agentSelector,
	install adapterInstaller,
) error {
	out := cmd.OutOrStdout()
	fmt.Fprintln(out, "Welcome to Alcubi Delegator.")
	fmt.Fprintln(out)
	if err := setInitTelemetry(s, cfg, options.telemetry); err != nil {
		return err
	}
	if options.agent == "" && selector == nil {
		return errors.New("dg init requires an interactive terminal; use dg init --agent NAME for scripted setup")
	}

	if cfg.DefaultAgent == "" {
		fmt.Fprintln(out, "Current default agent: none")
	} else {
		fmt.Fprintf(out, "Current default agent: %s\n", displayAgentName(cfg.DefaultAgent))
	}

	agents, err := s.Agents()
	if err != nil {
		return err
	}
	choices := discoverInitAgents(agents)

	if options.agent != "" {
		choice, found := choiceNamed(choices, options.agent)
		if found && choice.NeedsAdapter && selector != nil {
			ready, err := prepareAdapter(cmd, s, &choice, install)
			if err != nil {
				return err
			}
			if !ready {
				return writeIncompleteInit(out)
			}
		}
		change, err := setSetting(s, "default_agent", options.agent)
		if err != nil {
			return err
		}
		if change.Notice != "" {
			fmt.Fprintln(out, change.Notice)
		}
		cfg.DefaultAgent = options.agent
		return completeInit(cmd, s, cfg, false)
	}

	if len(choices) == 0 {
		fmt.Fprintln(out, "\nNo supported Agent Client Protocol (ACP) command was found.")
		fmt.Fprintln(out, "Register one with:")
		fmt.Fprintln(out, "    dg agents add NAME --command /path/to/executable")
		return writeIncompleteInit(out)
	}

	labels, current := choiceLabels(choices, cfg.DefaultAgent)
	selected, chose, err := selector(cmd.InOrStdin(), out, labels, current)
	if err != nil {
		return err
	}
	if !chose {
		if choice, found := choiceNamed(choices, cfg.DefaultAgent); found && !choice.NeedsAdapter {
			fmt.Fprintln(out, "Default agent was not changed.")
			return completeInit(cmd, s, cfg, true)
		}
		return writeIncompleteInit(out)
	}

	choice := choices[selected]
	if choice.NeedsAdapter {
		ready, err := prepareAdapter(cmd, s, &choice, install)
		if err != nil {
			return err
		}
		if !ready {
			return writeIncompleteInit(out)
		}
	}
	change, err := setSetting(s, "default_agent", choice.Agent.Name)
	if err != nil {
		return err
	}
	if change.Notice != "" {
		fmt.Fprintln(out, change.Notice)
	}
	cfg.DefaultAgent = choice.Agent.Name
	return completeInit(cmd, s, cfg, true)
}

func prepareAdapter(
	cmd *cobra.Command, s *store.Store, choice *initAgentChoice, install adapterInstaller,
) (bool, error) {
	out := cmd.OutOrStdout()
	prompt := newInitPrompter(cmd.InOrStdin(), out)
	connectors, err := connector.Dir()
	if err != nil {
		return false, err
	}
	installArgv := adapterInstallArgv(connectors, choice.Adapter)
	fmt.Fprintf(out, "\nDelegator uses Agent Client Protocol (ACP) to communicate with %s while it runs ticket tasks.\n",
		displayAgentName(choice.Agent.Name))
	fmt.Fprintf(out, "The required ACP command %s is not available.\n", choice.Adapter.Executable)
	fmt.Fprintf(out, "Delegator installs it into %s, which doesn't need admin rights.\n", connectors)
	wantInstall, err := prompt.confirm("Install it now with " + commandText(installArgv) + "?")
	if err != nil {
		return false, err
	}
	if wantInstall {
		if err := install(cmd, choice.Adapter); err != nil {
			return false, err
		}
		if _, err := agentExecutable(choice.Agent); err == nil {
			choice.NeedsAdapter = false
			return true, nil
		}
		path, err := installedAdapterPath(connectors, choice.Adapter)
		if err == nil {
			choice.Agent.Argv[0] = path
			choice.Agent.InstallHint = ""
			if err := s.SaveAgent(choice.Agent); err != nil {
				return false, err
			}
			fmt.Fprintf(out, "Using installed ACP command: %s\n", path)
			choice.NeedsAdapter = false
			return true, nil
		}
		fmt.Fprintf(out, "npm completed, but Delegator could not find %s in %s: %v\n",
			choice.Adapter.Executable, connectors, err)
		fmt.Fprintln(out, "Enter the full ACP command path below.")
	}

	command, read, err := prompt.line("ACP command or absolute path (leave blank to cancel): ")
	if err != nil || !read || command == "" {
		return false, err
	}
	choice.Agent.Argv[0] = command
	if _, err := agentExecutable(choice.Agent); err != nil {
		return false, fmt.Errorf("agent command %q is not executable: %w", command, err)
	}
	choice.Agent.InstallHint = ""
	if err := s.SaveAgent(choice.Agent); err != nil {
		return false, err
	}
	choice.NeedsAdapter = false
	return true, nil
}

func installedAdapterPath(connectors string, spec adapterSpec) (string, error) {
	return exec.LookPath(connector.ExecutablePath(connectors, spec.Executable, runtime.GOOS))
}

func adapterInstallArgv(connectors string, spec adapterSpec) []string {
	return []string{"npm", "install", "--prefix", connectors, "-g", spec.Package}
}

func runAdapterInstaller(cmd *cobra.Command, spec adapterSpec) error {
	connectors, err := connector.Dir()
	if err != nil {
		return err
	}
	if _, err := exec.LookPath("npm"); err != nil {
		return fmt.Errorf("npm is needed to download the connector %s, and Delegator did not find it on the PATH",
			spec.Package)
	}
	if err := os.MkdirAll(connectors, 0o755); err != nil {
		return err
	}
	argv := adapterInstallArgv(connectors, spec)
	fmt.Fprintf(cmd.OutOrStdout(), "Running %s\n", commandText(argv))
	install := exec.Command(argv[0], argv[1:]...)
	install.Stdin = cmd.InOrStdin()
	install.Stdout = cmd.OutOrStdout()
	install.Stderr = cmd.ErrOrStderr()
	if err := install.Run(); err != nil {
		var exited *exec.ExitError
		if errors.As(err, &exited) {
			return fmt.Errorf("install %s: npm exited with status %d", spec.Executable, exited.ExitCode())
		}
		return fmt.Errorf("install %s: %w", spec.Executable, err)
	}
	return connector.Record(connectors, spec.Package, time.Now())
}

func writeIncompleteInit(out io.Writer) error {
	fmt.Fprintln(out, "\nSetup is incomplete until a default agent is selected.")
	return nil
}

func completeInit(cmd *cobra.Command, s *store.Store, cfg *config.Config, interactive bool) error {
	if err := initTelemetry(cmd, s, cfg, interactive); err != nil {
		return err
	}
	return writeCompletedInit(cmd.OutOrStdout(), cfg.DefaultAgent)
}

func writeCompletedInit(out io.Writer, agent string) error {
	fmt.Fprintln(out, "\nSetup complete.")
	fmt.Fprintf(out, "\nDefault agent: %s\n", displayAgentName(agent))
	fmt.Fprintln(out, "\nThe default agent will be used to execute ticket tasks with your user permissions.")
	fmt.Fprintln(out, "Agent runs can use tokens from your plan.")
	fmt.Fprintln(out, "\nNext steps:")
	fmt.Fprintln(out, "    dg          view the inbox")
	fmt.Fprintln(out, "    dg ticket create   create your first ticket")
	return nil
}
