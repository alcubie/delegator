package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/alcubie/delegator/internal/store"
)

type historyEntryJSON struct {
	At     time.Time       `json:"at"`
	Kind   string          `json:"kind"`
	Detail json.RawMessage `json:"detail"`
}

type historyJSON struct {
	TicketID int64              `json:"ticket_id"`
	Entries  []historyEntryJSON `json:"entries"`
}

func historyResultSchema() map[string]any {
	entry := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"at": map[string]any{"type": "string", "format": "date-time"},
			"kind": map[string]any{
				"type": "string",
				"examples": []string{
					store.HistoryStatus, store.HistoryRunStarted, store.HistoryRunEnded, store.EventMerge,
				},
			},
			"detail": map[string]any{"type": "object", "additionalProperties": true},
		},
		"required":             []string{"at", "kind", "detail"},
		"additionalProperties": true,
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"ticket_id": map[string]any{"type": "integer", "minimum": 1},
			"entries":   map[string]any{"type": "array", "items": entry},
		},
		"required":             []string{"ticket_id", "entries"},
		"additionalProperties": true,
	}
}

func historyCommand(dataDir *string) *cobra.Command {
	return rpcOperationCommand("ticket.history", &cobra.Command{
		Use:   "history <id>",
		Short: "Show the timeline of a ticket.",
		Long: "Show the status changes, the run starts and ends, and the other events of " +
			"one ticket, oldest first.",
		Example: `  dg ticket history 42`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := ticketArg(args[0])
			if err != nil {
				return err
			}
			if id < 1 {
				return fmt.Errorf("ticket id must be positive, got %d", id)
			}
			return store.With(*dataDir, func(s *store.Store) error {
				entries, err := s.History(id)
				if err != nil {
					return err
				}
				value := historyValue(id, entries)
				return writeValue(cmd.OutOrStdout(), value, false, func(out io.Writer) {
					writeHistory(out, value)
				})
			})
		},
	})
}

func historyValue(ticketID int64, entries []store.HistoryEntry) historyJSON {
	value := historyJSON{TicketID: ticketID, Entries: make([]historyEntryJSON, 0, len(entries))}
	for _, e := range entries {
		value.Entries = append(value.Entries, historyEntryJSON{At: e.At, Kind: e.Kind, Detail: e.Detail})
	}
	return value
}

func writeHistory(out io.Writer, value historyJSON) {
	for _, e := range value.Entries {
		fmt.Fprintf(out, "%s  %s\n", e.At.Format(time.RFC3339), historySentence(e))
	}
}

func historySentence(e historyEntryJSON) string {
	var d struct {
		From     *string `json:"from"`
		To       string  `json:"to"`
		Run      int64   `json:"run"`
		ExitCode *int    `json:"exit_code"`
		Agent    *string `json:"agent"`
		Into     string  `json:"into"`
		Commit   string  `json:"commit"`
	}
	if err := json.Unmarshal(e.Detail, &d); err != nil {
		return e.Kind
	}
	switch e.Kind {
	case store.HistoryStatus:
		if d.From == nil {
			return fmt.Sprintf("Created as %s", d.To)
		}
		return fmt.Sprintf("Status %s → %s", *d.From, d.To)
	case store.HistoryRunStarted:
		if d.Agent == nil {
			return fmt.Sprintf("Run %d started", d.Run)
		}
		return fmt.Sprintf("Run %d started with %s", d.Run, *d.Agent)
	case store.HistoryRunEnded:
		if d.ExitCode == nil {
			return fmt.Sprintf("Run %d ended", d.Run)
		}
		return fmt.Sprintf("Run %d ended with exit code %d", d.Run, *d.ExitCode)
	case store.EventMerge:
		commit := d.Commit
		if len(commit) > 7 {
			commit = commit[:7]
		}
		return fmt.Sprintf("Merged into %s (%s)", d.Into, commit)
	}
	return e.Kind
}
