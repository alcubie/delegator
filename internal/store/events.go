// Ticket events record what happens to a ticket that isn't a status change.

package store

import (
	"database/sql"
	"encoding/json"
	"time"
)

const (
	EventMerge        = "merge"
	EventForcedAccept = "forced_accept"
	EventRename       = "rename"

	EventDependencyAdded   = "dependency_added"
	EventDependencyRemoved = "dependency_removed"
)

// Event is one row of ticket_events. Detail is a JSON object whose keys
// depend on Kind.
type Event struct {
	Kind   string
	Detail json.RawMessage
	At     time.Time
}

// addEvent records an event within the caller's transaction. A nil detail
// stores an empty object.
func addEvent(tx *sql.Tx, ticketID int64, kind string, detail any, at time.Time) error {
	if detail == nil {
		detail = struct{}{}
	}
	encoded, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
		INSERT INTO ticket_events (ticket_id, kind, detail, at)
		VALUES (?, ?, ?, ?)`, ticketID, kind, string(encoded), rfc3339(at))
	return err
}

// AddEvent records an event of a ticket at the current time.
func (s *Store) AddEvent(ticketID int64, kind string, detail any) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := addEvent(tx, ticketID, kind, detail, time.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

// Events returns the events of a ticket in the order they were recorded.
func (s *Store) Events(ticketID int64) ([]Event, error) {
	rows, err := s.db.Query(`
		SELECT kind, detail, at FROM ticket_events
		WHERE ticket_id = ? ORDER BY id`, ticketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []Event
	for rows.Next() {
		var e Event
		var detail string
		if err := rows.Scan(&e.Kind, &detail, timeColumn{&e.At}); err != nil {
			return nil, err
		}
		e.Detail = json.RawMessage(detail)
		events = append(events, e)
	}
	return events, rows.Err()
}
