package store

import "database/sql"

// ReadyMerge is a ready ticket that reported a commit, with the commit of the
// default branch at its last conflict check. An empty CheckedBase means that
// the ticket has not been checked. MergesCleanly is the verdict of that check,
// and is nil for a ticket without one.
type ReadyMerge struct {
	ID            int64
	Commit        string
	CheckedBase   string
	MergesCleanly *bool

	// ConflictRunBase is the commit of the default branch for which a conflict
	// run started. It is empty for a ticket without one.
	ConflictRunBase string

	// Branch is the ticket branch, empty for a ticket without one.
	Branch string

	// LandedCommit is the ticket tip that was found landed, empty when none was.
	LandedCommit string

	// NotLandedTip and NotLandedBase are the ticket tip and the commit of the
	// default branch of the last check that found the ticket not landed. Both
	// are empty for a ticket without such a check.
	NotLandedTip  string
	NotLandedBase string
}

type ReadyProject struct {
	Project Project
	Tickets []ReadyMerge
}

// ReadyMerges returns the ready tickets that reported a commit, grouped by
// their project, for the projects that are not archived. A project without
// such a ticket is absent, so a caller starts no Git process for it, and a
// ticket that reported no commit holds nothing to merge.
//
// The groups come in the order of the project path and the tickets of a group
// in the order of their id.
func (s *Store) ReadyMerges() ([]ReadyProject, error) {
	return s.readyMerges("AND projects.archived_at IS NULL")
}

// ReadyMerge returns the ready ticket id that reported a commit, in its project
// whether or not the project is archived. It is nil for any other ticket.
func (s *Store) ReadyMerge(id int64) (*ReadyProject, error) {
	ready, err := s.readyMerges("AND tickets.id = ?", id)
	if err != nil || len(ready) == 0 {
		return nil, err
	}
	return &ready[0], nil
}

func (s *Store) readyMerges(filter string, args ...any) ([]ReadyProject, error) {
	rows, err := s.db.Query(`
		SELECT projects.id, projects.path, projects.default_branch,
		       COALESCE(projects.name, ''), projects.archived_at,
		       tickets.id, tickets.commit_id,
		       COALESCE(tickets.checked_base_commit, ''),
		       tickets.checked_merges_cleanly,
		       COALESCE(tickets.conflict_run_base, ''),
		       COALESCE(tickets.branch, ''),
		       COALESCE(tickets.landed_commit, ''),
		       COALESCE(tickets.not_landed_tip, ''),
		       COALESCE(tickets.not_landed_base, '')
		FROM tickets
		JOIN projects ON projects.id = tickets.project_id
		WHERE tickets.status = ?
		      AND COALESCE(tickets.commit_id, '') <> ''
		      `+filter+`
		ORDER BY projects.path, tickets.id`, append([]any{Ready}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ready []ReadyProject
	for rows.Next() {
		var p Project
		var m ReadyMerge
		var verdict sql.NullBool
		if err := rows.Scan(
			&p.ID, &p.Path, &p.DefaultBranch, &p.Name, timeColumn{&p.ArchivedAt},
			&m.ID, &m.Commit, &m.CheckedBase, &verdict, &m.ConflictRunBase,
			&m.Branch, &m.LandedCommit, &m.NotLandedTip, &m.NotLandedBase); err != nil {
			return nil, err
		}
		if verdict.Valid {
			m.MergesCleanly = &verdict.Bool
		}
		if len(ready) == 0 || ready[len(ready)-1].Project.ID != p.ID {
			ready = append(ready, ReadyProject{Project: p})
		}
		last := &ready[len(ready)-1]
		last.Tickets = append(last.Tickets, m)
	}
	return ready, rows.Err()
}

// SetConflictCheck records the commit of the default branch that the ticket was
// checked against and whether the ticket merged cleanly into it, so the next
// check of that ticket waits for the branch to move.
func (s *Store) SetConflictCheck(id int64, base string, mergesCleanly bool) error {
	_, err := s.db.Exec(
		"UPDATE tickets SET checked_base_commit = ?, checked_merges_cleanly = ? WHERE id = ?",
		base, mergesCleanly, id)
	return err
}

// SetConflictRunBase records the commit of the default branch for which a
// conflict run started, so the next command doesn't start a second run for it.
func (s *Store) SetConflictRunBase(id int64, base string) error {
	_, err := s.db.Exec("UPDATE tickets SET conflict_run_base = ? WHERE id = ?", base, id)
	return err
}

// SetLanded records the ticket tip that was found landed and clears the not
// landed check.
func (s *Store) SetLanded(id int64, tip string) error {
	_, err := s.db.Exec(
		"UPDATE tickets SET landed_commit = ?, not_landed_tip = NULL, not_landed_base = NULL WHERE id = ?",
		tip, id)
	return err
}

// SetNotLanded records the ticket tip and the commit of the default branch
// that the ticket was found not landed against, so the next check of that
// ticket waits for either to move.
func (s *Store) SetNotLanded(id int64, tip, base string) error {
	_, err := s.db.Exec(
		"UPDATE tickets SET landed_commit = NULL, not_landed_tip = ?, not_landed_base = ? WHERE id = ?",
		tip, base, id)
	return err
}
