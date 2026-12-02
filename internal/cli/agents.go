package cli

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/alcubie/delegator/internal/config"
	"github.com/alcubie/delegator/internal/connector"
	"github.com/alcubie/delegator/internal/store"
)

type agentsJSON struct {
	ConnectorsDir string      `json:"connectors_dir"`
	Agents        []agentJSON `json:"agents"`
}

type agentJSON struct {
	Name  string   `json:"name"`
	Argv  []string `json:"argv"`
	Found bool     `json:"found"`
	Path  string   `json:"path,omitempty"`
	// Adapter is present only when the command is missing and dg init would
	// still offer the agent.
	Adapter *adapterJSON `json:"adapter,omitempty"`
}

type adapterJSON struct {
	Command string `json:"command"`
	Package string `json:"package"`
}

// agentsCommand lists the agent programs that delegator knows and owns the
// command that adds a locally installed or custom one.
func agentsCommand(dataDir *string, cfg *config.Config) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "agents",
		Short: "List available Agent Client Protocol (ACP) commands",
		Long: "List registered Agent Client Protocol (ACP) commands that are available on PATH, including their " +
			"resolved executable, resume support, and which one is the default.",
		Example: `  dg agents
  dg agents --all`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var agents []store.Agent
			if err := withStore(*dataDir, cfg, func(s *store.Store) error {
				var err error
				agents, err = s.Agents()
				return err
			}); err != nil {
				return err
			}
			values, err := agentValues(agents)
			if err != nil {
				return err
			}
			return writeValue(cmd.OutOrStdout(), values, false, func(out io.Writer) {
				writeAgents(out, agents, cfg.DefaultAgent, all)
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false,
		"include registered agents whose executable is missing (default: show available agents only)")
	cmd.AddCommand(addAgentCommand(dataDir, cfg))
	cmd.AddCommand(agentModelsCommand(dataDir, cfg))
	cmd.AddCommand(installAgentCommand())
	return rpcOperationCommand("agents", cmd)
}

// agentValues holds every registered agent, in the order the store returns
// them, whether or not its executable is on PATH; --all selects what the
// terminal list shows and leaves the structured result alone. An instance with
// no agents is an empty array rather than null.
func agentValues(agents []store.Agent) (agentsJSON, error) {
	dir, err := connector.Dir()
	if err != nil {
		return agentsJSON{}, err
	}
	values := make([]agentJSON, 0, len(agents))
	for _, agent := range agents {
		path, err := agentExecutable(agent)
		value := agentJSON{Name: agent.Name, Argv: agent.Argv, Found: err == nil, Path: path}
		if spec, installable := installableAdapter(agent); installable {
			value.Adapter = &adapterJSON{Command: spec.Executable, Package: spec.Package}
		}
		values = append(values, value)
	}
	return agentsJSON{ConnectorsDir: dir, Agents: values}, nil
}

// agentsResultSchema describes the object returned by agents: the shared
// connectors directory and the array of registered agents.
func agentsResultSchema() map[string]any {
	agent := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name": map[string]any{"type": "string"},
			"argv": map[string]any{
				"type":     "array",
				"items":    map[string]any{"type": "string"},
				"minItems": 1,
			},
			"found": map[string]any{"type": "boolean"},
			"path":  map[string]any{"type": "string"},
			"adapter": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{"type": "string"},
					"package": map[string]any{"type": "string"},
				},
				"required":             []string{"command", "package"},
				"additionalProperties": true,
			},
		},
		"required":             []string{"name", "argv", "found"},
		"additionalProperties": true,
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"connectors_dir": map[string]any{"type": "string"},
			"agents":         map[string]any{"type": "array", "items": agent},
		},
		"required":             []string{"connectors_dir", "agents"},
		"additionalProperties": true,
	}
}

func writeAgents(out io.Writer, agents []store.Agent, defaultName string, all bool) {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tCOMMAND\tPATH\tRESUME\tDEFAULT")
	for _, agent := range agents {
		path, err := agentExecutable(agent)
		if err != nil && !all {
			continue
		}
		pathResult := path
		if err != nil {
			pathResult = "missing"
		}
		resume := "no"
		if len(agent.Resume) != 0 {
			resume = "yes"
		}
		marker := ""
		if agent.Name == defaultName {
			marker = "*"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", agent.Name, commandText(agent.Argv), pathResult, resume, marker)
		if err != nil && agent.InstallHint != "" {
			fmt.Fprintf(w, "\t%s\n", agent.InstallHint)
		}
	}
	_ = w.Flush()
	fmt.Fprintln(out, "PATH lookup confirms only that the command exists; it does not prove the agent works.")
}

// agentExecutable is the CLI's definition of an available registry entry.
// Keep the environment-dependent lookup in connector rather than in the store,
// whose validation is limited to the registry data itself.
func agentExecutable(agent store.Agent) (string, error) {
	return connector.Find(agent.Argv[0])
}

func commandText(argv []string) string {
	parts := make([]string, len(argv))
	for i, arg := range argv {
		if arg == "" || strings.ContainsAny(arg, " \t\n\"'") {
			parts[i] = strconv.Quote(arg)
		} else {
			parts[i] = arg
		}
	}
	return strings.Join(parts, " ")
}

// agentModelsResultSchema describes the model IDs serialized by
// agents.models. The list is whatever the agent advertises, so no alternative
// enumerates it.
func agentModelsResultSchema() map[string]any {
	return map[string]any{
		"type":  "array",
		"items": map[string]any{"type": "string"},
	}
}

// agentModelsCommand probes one agent for the models it offers, which are the
// values default_model accepts while that agent is the default. The agent is
// named rather than taken from default_agent, so a caller can read the models
// of an agent it is about to select.
func agentModelsCommand(dataDir *string, cfg *config.Config) *cobra.Command {
	return rpcOperationCommand("agents.models", &cobra.Command{
		Use:   "models <name>",
		Short: "List the models an agent offers",
		Long: "Start one registered Agent Client Protocol (ACP) command, list the model IDs it " +
			"advertises, and stop it. Those IDs are the values that default_model accepts.",
		Example: `  dg agents models claude`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withStore(*dataDir, cfg, func(s *store.Store) error {
				if err := checkAgent(s, args[0]); err != nil {
					return err
				}
				agent, err := s.Agent(args[0])
				if err != nil {
					return err
				}
				models, err := probeModels(agent)
				if err != nil {
					return err
				}
				// A selector with no values must still read as an array,
				// which is what discovery publishes.
				if models == nil {
					models = []string{}
				}
				return writeValue(cmd.OutOrStdout(), models, false, func(out io.Writer) {
					for _, model := range models {
						fmt.Fprintln(out, model)
					}
				})
			})
		},
	})
}

func addAgentCommand(dataDir *string, cfg *config.Config) *cobra.Command {
	var path, command string
	var arguments []string
	cmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Add or update an Agent Client Protocol (ACP) command",
		Long: "Register a custom Agent Client Protocol (ACP) command, or set the executable path of a known agent. " +
			"Repeated --arg values define the arguments passed to a custom command.",
		Example: `  dg agents add codex --path /opt/bin/codex-acp
  dg agents add local --command /opt/bin/local-agent --arg serve --arg=--acp`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if path != "" && command != "" {
				return errors.New("--path and --command cannot be used together")
			}
			return withStore(*dataDir, cfg, func(s *store.Store) error {
				agent, err := s.Agent(args[0])
				known := err == nil
				if err != nil && !errors.Is(err, store.ErrInvalidAgent) {
					return err
				}
				if path != "" {
					if !known {
						return errors.New("--path can only update a known agent; use --command for a new agent")
					}
					agent.Argv[0] = path
				} else if command != "" {
					agent = store.Agent{Name: args[0], Argv: append([]string{command}, arguments...)}
				} else {
					return errors.New("one of --path or --command is required")
				}
				if path != "" && cmd.Flags().Changed("arg") {
					agent.Argv = append([]string{path}, arguments...)
				}
				if _, err := agentExecutable(agent); err != nil {
					return fmt.Errorf("agent command %q is not executable: %w", agent.Argv[0], err)
				}
				agent.InstallHint = ""
				return s.SaveAgent(agent)
			})
		},
	}
	cmd.Flags().StringVar(&path, "path", "",
		"set this executable path for a known agent (mutually exclusive with --command)")
	cmd.Flags().StringVar(&command, "command", "",
		"register this executable as a custom agent command (mutually exclusive with --path)")
	cmd.Flags().StringArrayVar(&arguments, "arg", nil,
		"append this argument to the custom command in order (may be repeated)")
	return rpcOperationCommand("agents.add", cmd)
}
