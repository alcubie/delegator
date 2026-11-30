// Terminal inbox rendering. internal/inbox owns grouping and ordering; this
// file renders headings and notes, with row layout in row.go.

package cli

import (
	"fmt"
	"io"
	"time"

	"github.com/alcubie/delegator/internal/config"
	"github.com/alcubie/delegator/internal/inbox"
	"github.com/alcubie/delegator/internal/run"
	"github.com/alcubie/delegator/internal/store"
)

// emptyGroup is the line below the heading of a group that holds no ticket.
const emptyGroup = "  none"

// emptyInbox replaces empty group headings with guidance for creating a first
// ticket.
const emptyInbox = "There are no active tickets. Use `dg ticket create` to add."

// Always show queue state so users can distinguish paused work from an idle
// queue.
const (
	statusRunning = "Status: Running"
	statusPaused  = "Status: Paused"
)

// statusLine renders queue state with color controlled by mode and the output
// terminal.
func statusLine(out io.Writer, box inbox.Inbox, mode colourMode) string {
	if box.QueueRunning {
		return colour(mode.on(out), green, statusRunning)
	}
	return colour(mode.on(out), yellow, statusPaused)
}

// group is one heading of the inbox and the tickets below it.
type group struct {
	heading string
	tickets []store.OpenTicket
}

// doneHeading labels DONE with its configured acceptance window in hours.
func doneHeading(window time.Duration) string {
	return fmt.Sprintf("DONE (last %dh)", int(window.Hours()))
}

// groups returns inbox sections in a fixed order, with recently accepted work
// first. Empty groups keep their headings except FAILED, which appears only
// when action is needed. done supplies the DONE display window.
func groups(box inbox.Inbox, done time.Duration) []group {
	gs := []group{
		{doneHeading(done), box.Done},
		{"READY", box.Ready},
		{"RUNNING", box.Running},
	}
	if len(box.Failed) > 0 {
		gs = append(gs, group{"FAILED", box.Failed})
	}
	return append(gs, group{"QUEUED", box.Queued})
}

// widths calculates shared ID and project column widths so all groups align.
func widths(gs []group) (id, project int) {
	id = minIDWidth
	for _, g := range gs {
		gid, gproject := ticketWidths(g.tickets)
		id, project = max(id, gid), max(project, gproject)
	}
	return id, project
}

// empty reports whether every group is empty, including DONE.
func empty(gs []group) bool {
	for _, g := range gs {
		if len(g.tickets) > 0 {
			return false
		}
	}
	return true
}

// conflictNote marks a ready ticket whose change no longer merges into the
// default branch of its project. dg ticket show names the branch.
const conflictNote = "conflict"

// landedNote marks a ready ticket whose commit is already in the default
// branch of its project, so it only waits for an accept.
const landedNote = "merged"

// landedAnswers holds the landed answer of each ready ticket, keyed by ticket,
// with the same gaps as mergeAnswers.
type landedAnswers map[int64]*bool

// landedAnswersFor reads the landed answer of each ready ticket.
func landedAnswersFor(s *store.Store) (landedAnswers, error) {
	answers, err := run.LandedAnswers(s)
	return landedAnswers(answers), err
}

// mergeAnswers holds the merge answer of each ready ticket, keyed by ticket.
// A ticket without an entry has no answer: it is not ready, it holds no
// commit, or Git failed to answer for it.
type mergeAnswers map[int64]*bool

// note returns the marker of one row, which is empty for every ticket but one
// whose change conflicts.
func (a mergeAnswers) note(id int64) string {
	if clean := a[id]; clean != nil && !*clean {
		return conflictNote
	}
	return ""
}

// mergeAnswersFor reads the merge answer of each ready ticket from the store,
// which checks the tickets whose base moved. The default branch moves while a
// ticket waits for review, and this marker is the only sign of the conflict
// when no automatic run started for it. A Git failure leaves that ticket
// without an answer rather than refusing the whole inbox.
func mergeAnswersFor(s *store.Store) (mergeAnswers, error) {
	answers, err := run.MergeAnswers(s)
	return mergeAnswers(answers), err
}

// rowNote shows elapsed time for running tickets, blockers for queued
// tickets, and for ready ones that the commit landed or conflicts with the
// default branch. Other rows
// have no note; ready tickets must not keep counting their completed runs.
func rowNote(t store.OpenTicket, now time.Time, merges mergeAnswers, landed landedAnswers) string {
	switch t.Status {
	case store.Running:
		return elapsed(t.Started, now)
	case store.Queued:
		return dependsOnText(t.DependsOn)
	case store.Ready:
		if l := landed[t.ID]; l != nil && *l {
			return landedNote
		}
		return merges.note(t.ID)
	}
	return ""
}

// dependsOnText formats blocker IDs, or returns empty when there are none.
// The QUEUED heading supplies the explanation.
func dependsOnText(ids []int64) string {
	if len(ids) == 0 {
		return ""
	}
	return ticketNames(ids)
}

// writeInbox renders using the supplied time for repeatable elapsed values.
// done supplies the acceptance window shown in the heading, and merges the
// answer that marks a ready ticket in conflict, and landed the answer that
// marks one that has merged.
func writeInbox(
	out io.Writer, box inbox.Inbox, mode colourMode, now time.Time, done time.Duration, merges mergeAnswers,
	landed landedAnswers,
) {
	gs := groups(box, done)
	fmt.Fprintln(out, statusLine(out, box, mode))
	if empty(gs) {
		fmt.Fprintln(out, emptyInbox)
		return
	}

	idWidth, projectWidth := widths(gs)
	rowWidth := outputWidth(out)
	for _, g := range gs {
		fmt.Fprintln(out, g.heading)
		if len(g.tickets) == 0 {
			fmt.Fprintln(out, emptyGroup)
			continue
		}
		for _, t := range g.tickets {
			fmt.Fprintln(out, ticketRow(t, idWidth, projectWidth, rowWidth, rowNote(t, now, merges, landed)))
		}
	}
}

// showInbox builds the inbox using the configured DONE window.
func showInbox(dataDir string, cfg *config.Config) (inboxJSON, error) {
	done := cfg.DoneWindow()
	var value inboxJSON
	err := withStore(dataDir, cfg, func(s *store.Store) error {

		now := time.Now()
		box, err := inbox.Get(s, now.Add(-done))
		if err != nil {
			return err
		}
		merges, err := mergeAnswersFor(s)
		if err != nil {
			return err
		}
		landed, err := landedAnswersFor(s)
		if err != nil {
			return err
		}
		value = inboxValue(box, now, done, merges, landed)
		return nil
	})
	return value, err
}
