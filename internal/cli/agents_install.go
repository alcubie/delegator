package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/alcubie/delegator/internal/connector"
)

func installAgentCommand() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "install <agent>",
		Short: "Install the connector of an agent",
		Long: "Install the Agent Client Protocol (ACP) connector of a known agent into the shared " +
			"connectors directory with npm, and record it. The output of npm passes through as npm " +
			"writes it. With --dry-run, print the npm command and don't run it.",
		Example: `  dg agents install claude
  dg agents install codex --dry-run`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			spec, known := adapterSpecs[args[0]]
			if !known {
				return fmt.Errorf("agent %q has no connector to install; agents with one: %s",
					args[0], connectorAgentNames())
			}
			if dryRun {
				dir, err := connector.Dir()
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), commandText(adapterInstallArgv(dir, spec)))
				return nil
			}
			return runAdapterInstaller(cmd, spec)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the npm command without running it")
	return rpcOperationCommand("agents.install", cmd)
}

func connectorAgentNames() string {
	names := make([]string, 0, len(adapterSpecs))
	for name := range adapterSpecs {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}
