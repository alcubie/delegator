package store

import (
	"encoding/json"
	"sort"
	"time"
)

const (
	HistoryStatus     = "status"
	HistoryRunStarted = "run_started"
	HistoryRunEnded   = "run_ended"
)

// HistoryEntry is one moment in the timeline of a ticket. Detail is a JSON
// object whose keys depend on Kind.
type HistoryEntry struct {
	At     time.Time
	Kind   string
	Detail json.RawMessage
}

// History merges the transitions, the runs and the events of a ticket into
// one timeline, oldest first. Entries of the same time keep the order of
// their sources: transitions, then runs, then events.
func (s *Store) History(ticketID int64) ([]HistoryEntry, error) {
	if err := ticketExists(s.db, ticketID); err != nil {
		return nil, err
	}
	var entries []HistoryEntry
	add := func(at time.Time, kind string, detail any) error {
		encoded, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		entries = append(entries, HistoryEntry{At: at, Kind: kind, Detail: encoded})
		return nil
	}

	rows, err := s.db.Query(`
		SELECT from_status, to_status, at FROM transitions
		WHERE ticket_id = ? ORDER BY id`, ticketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var from *string
		var to string
		var at time.Time
		if err := rows.Scan(&from, &to, timeColumn{&at}); err != nil {
			return nil, err
		}
		if err := add(at, HistoryStatus, map[string]any{"from": from, "to": to}); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	runs, err := s.Runs(ticketID)
	if err != nil {
		return nil, err
	}
	for i := len(runs) - 1; i >= 0; i-- {
		run := runs[i]
		started := map[string]any{"run": run.ID, "agent": nil}
		if run.Agent != "" {
			started["agent"] = run.Agent
		}
		if err := add(run.StartedAt, HistoryRunStarted, started); err != nil {
			return nil, err
		}
		if run.EndedAt.IsZero() {
			continue
		}
		ended := map[string]any{"run": run.ID, "exit_code": nil}
		if run.ExitCode.Valid {
			ended["exit_code"] = run.ExitCode.V
		}
		if err := add(run.EndedAt, HistoryRunEnded, ended); err != nil {
			return nil, err
		}
	}

	events, err := s.Events(ticketID)
	if err != nil {
		return nil, err
	}
	for _, e := range events {
		entries = append(entries, HistoryEntry{At: e.At, Kind: e.Kind, Detail: e.Detail})
	}

	sort.SliceStable(entries, func(i, j int) bool { return entries[i].At.Before(entries[j].At) })
	return entries, nil
}
