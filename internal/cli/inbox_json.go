// JSON inbox rendering shares grouping and ordering with terminal output
// through internal/inbox.

package cli

import (
	"time"

	"github.com/alcubie/delegator/internal/inbox"
	"github.com/alcubie/delegator/internal/store"
)

// Queue states correspond to the terminal status line.
const (
	queueRunning = "running"
	queuePaused  = "paused"
)

// inboxJSON holds queue state and the same groups as terminal output.
type inboxJSON struct {
	Queue     string            `json:"queue"`
	DoneHours int               `json:"done_hours"`
	Done      []inboxTicketJSON `json:"done"`
	Ready     []inboxTicketJSON `json:"ready"`
	Running   []inboxTicketJSON `json:"running"`
	Failed    []inboxTicketJSON `json:"failed"`
	Queued    []inboxTicketJSON `json:"queued"`

	box    inbox.Inbox
	now    time.Time
	done   time.Duration
	merges mergeAnswers
	landed landedAnswers
}

// inboxTicketJSON represents one inbox row. Fields shared with the show result
// use the same names.
type inboxTicketJSON struct {
	ID            int64   `json:"id"`
	Title         string  `json:"title"`
	Status        string  `json:"status"`
	Project       string  `json:"project"`
	DependsOn     []int64 `json:"depends_on"`
	AllDependsOn  []int64 `json:"all_depends_on"`
	Blocks        []int64 `json:"blocks"`
	Runs          int     `json:"runs"`
	MergesCleanly *bool   `json:"merges_cleanly"`
	Landed        *bool   `json:"landed"`

	// Timestamps use RFC 3339; absent times are null. Started is the
	// latest run start, allowing clients to update elapsed time without
	// fetching a new value every second.
	Created  *time.Time `json:"created"`
	Accepted *time.Time `json:"accepted"`
	Started  *time.Time `json:"started"`
}

// inboxResultSchema describes inboxJSON for RPC discovery. References keep the
// row contract shared by every group, and additional properties remain valid
// because adding fields does not change jsonSchema.
func inboxResultSchema() map[string]any {
	timestamp := map[string]any{
		"type":   []string{"string", "null"},
		"format": "date-time",
	}
	ticket := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":      map[string]any{"type": "integer"},
			"title":   map[string]any{"type": "string"},
			"status":  ticketStatusSchema(),
			"project": map[string]any{"type": "string"},
			"depends_on": map[string]any{
				"description": "Unfinished prerequisite ticket IDs, in ascending order.",
				"type":        "array",
				"items":       map[string]any{"type": "integer", "minimum": 1},
			},
			"all_depends_on": map[string]any{"description": "All prerequisite ticket IDs, including completed tickets and tickets outside the inbox, in ascending order.", "type": "array", "items": map[string]any{"type": "integer", "minimum": 1}},
			"blocks":         map[string]any{"description": "All dependent ticket IDs, including completed tickets and tickets outside the inbox, in ascending order.", "type": "array", "items": map[string]any{"type": "integer", "minimum": 1}},
			"runs":           map[string]any{"description": "Number of recorded runs of the ticket, including failed and cancelled runs.", "type": "integer", "minimum": 0},
			"created":        timestamp,
			"accepted":       timestamp,
			"started":        timestamp,
			"merges_cleanly": mergesCleanlySchema(),
			"landed": map[string]any{
				"type": []string{"boolean", "null"},
				"description": "Whether the commit of the ticket is already in the default branch " +
					"of its project, or null for a ticket that holds no commit waiting to be merged.",
			},
		},
		"required":             []string{"id", "title", "status", "project", "depends_on", "all_depends_on", "blocks", "runs", "created", "accepted", "started", "merges_cleanly", "landed"},
		"additionalProperties": true,
	}
	groups := map[string]any{}
	for _, name := range []string{"done", "ready", "running", "failed", "queued"} {
		groups[name] = map[string]any{
			"type":  "array",
			"items": map[string]any{"$ref": "#/definitions/ticket"},
		}
	}
	groups["queue"] = map[string]any{"type": "string", "enum": []string{queueRunning, queuePaused}}
	groups["done_hours"] = map[string]any{"type": "integer", "minimum": 0}
	return map[string]any{
		"type":                 "object",
		"properties":           groups,
		"required":             []string{"queue", "done_hours", "done", "ready", "running", "failed", "queued"},
		"additionalProperties": true,
		"definitions":          map[string]any{"ticket": ticket},
	}
}

// inboxTickets converts a group to JSON rows. Empty groups use [] rather than
// null. merges and landed hold answers for the ready group alone, so every other row
// reports null.
func inboxTickets(tickets []store.OpenTicket, merges mergeAnswers, landed landedAnswers) []inboxTicketJSON {
	rows := make([]inboxTicketJSON, 0, len(tickets))
	for _, t := range tickets {
		rows = append(rows, inboxTicketJSON{
			ID:            t.ID,
			Title:         t.Title,
			Status:        string(t.Status),
			Project:       t.Project,
			DependsOn:     append([]int64{}, t.DependsOn...),
			AllDependsOn:  append([]int64{}, t.AllDependsOn...),
			Blocks:        append([]int64{}, t.Blocks...),
			Runs:          t.Runs,
			Created:       nullableTime(t.Created),
			Accepted:      nullableTime(t.Accepted),
			Started:       nullableTime(t.Started),
			MergesCleanly: merges[t.ID],
			Landed:        landed[t.ID],
		})
	}
	return rows
}

// queueState names the state of the queue in the word that the document holds.
func queueState(running bool) string {
	if running {
		return queueRunning
	}
	return queuePaused
}

// inboxValue turns the inbox into the value that dg writes. Its unexported
// fields hold the values the text renderer needs alongside the JSON form.
func inboxValue(box inbox.Inbox, now time.Time, done time.Duration, merges mergeAnswers, landed landedAnswers) inboxJSON {
	return inboxJSON{
		Queue:     queueState(box.QueueRunning),
		DoneHours: int(done / time.Hour),
		Done:      inboxTickets(box.Done, merges, landed),
		Ready:     inboxTickets(box.Ready, merges, landed),
		Running:   inboxTickets(box.Running, merges, landed),
		Failed:    inboxTickets(box.Failed, merges, landed),
		Queued:    inboxTickets(box.Queued, merges, landed),
		box:       box,
		now:       now,
		done:      done,
		merges:    merges,
		landed:    landed,
	}
}
