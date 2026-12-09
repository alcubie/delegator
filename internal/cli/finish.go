package cli

import (
	"errors"
	"fmt"
	"os"

	"github.com/alcubie/delegator/internal/config"
	"github.com/alcubie/delegator/internal/project"
	"github.com/alcubie/delegator/internal/store"
	"github.com/spf13/cobra"
)

// claudeSessionEnv is the variable Claude Code exports to the commands its
// tools run. A session sent to the background continues as a fork under a new
// ID, and exports that one.
const claudeSessionEnv = "CLAUDE_CODE_SESSION_ID"

// errCommitConflicts refuses a commit that no longer merges into the default
// branch. The agent is still in its session when it runs finish, so the
// message is the one that tells it what to do about the conflict.
var errCommitConflicts = errors.New("the commit conflicts with the default branch")

// errDefaultBranchHoldsCommit refuses a commit that the default branch already
// contains, which is what HEAD still names when a git commit failed.
var errDefaultBranchHoldsCommit = errors.New("the default branch already holds the commit")

// errCommitAlreadyReported refuses the commit that a running ticket reported
// before it was started again, which is what HEAD still names when the git
// commit of the new work failed.
var errCommitAlreadyReported = errors.New("this commit was already reported for the ticket")

func refuseReportedCommit() error {
	return fmt.Errorf("%w and the ticket was started again since: check that git commit succeeded and "+
		"read the output of the hooks if it didn't; if the new work changed nothing, commit with --allow-empty "+
		"and say why in the message; then run finish with the new commit",
		errCommitAlreadyReported)
}

func refuseHeldCommit(ticket store.Ticket) error {
	return fmt.Errorf("%w %s, so %s has no commit for this ticket: check that git commit succeeded and "+
		"read the output of the hooks if it didn't; if the work changed nothing, commit with --allow-empty "+
		"and say why in the message; then run finish with the new commit",
		errDefaultBranchHoldsCommit, ticket.Project.DefaultBranch, ticket.Branch)
}

func refuseConflict(ticket store.Ticket) error {
	into := ticket.Project.DefaultBranch
	return fmt.Errorf("%w %s: merge %s into %s, correct the conflicts, run the checks of the project again, "+
		"commit, and run finish with the new commit; do not rebase, because a rebase changes commits the "+
		"person has possibly reviewed",
		errCommitConflicts, into, into, ticket.Branch)
}

// callingSession returns the session of the Claude Code session that is
// running finish, when the ticket's latest run is a claude run. It returns the
// empty string otherwise, which leaves the stored session alone: a person
// finishing a ticket by hand from a Claude session of their own must not
// replace the session of a run by another agent.
func callingSession(s *store.Store, ticket store.Ticket) (string, error) {
	session := os.Getenv(claudeSessionEnv)
	if session == "" {
		return "", nil
	}
	run, err := s.Run(ticket.ID)
	if errors.Is(err, store.ErrNoRun) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if run.Agent != "claude" {
		return "", nil
	}
	return session, nil
}

// finishCommand returns a fresh finish command whose example uses commandPath.
func finishCommand(dataDir *string, cfg *config.Config, commandPath string) *cobra.Command {
	return rpcOperationCommand("finish", &cobra.Command{
		Use:   "finish <id> <commit>",
		Short: "Record the commit of a ticket and mark it Ready.",
		Long: "Record the ticket branch commit that contains the completed work and mark the " +
			"ticket ready for review. The commit must belong to the ticket's branch and must not be " +
			"one that the project's default branch already holds, and must still merge into the default " +
			"branch without conflicts. When the default branch holds it, check that git commit succeeded, or " +
			"commit with --allow-empty when the work changed nothing. When it conflicts, merge the default " +
			"branch into the ticket branch, correct the conflicts, commit, and finish with the new commit. " +
			"A running ticket refuses the commit it already reported, because the new work is not in it: " +
			"check that git commit succeeded, or commit with --allow-empty when the new work changed nothing.",
		Example: fmt.Sprintf("  %s 42 4f3c2b1", commandPath),
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := ticketArg(args[0])
			if err != nil {
				return err
			}
			return withStore(*dataDir, cfg, func(s *store.Store) error {
				ticket, err := s.Ticket(id)
				if err != nil {
					return err
				}
				// Report the state before consulting Git, without passing an
				// unvalidated commit to a ticket that cannot be finished.
				if ticket.Status != store.Running && ticket.Status != store.Failed && ticket.Status != store.Ready {
					return fmt.Errorf("%w: %s to %s",
						store.ErrInvalidTicketStateChange, ticket.Status, store.Ready)
				}
				if err := project.RequireGit(); err != nil {
					return err
				}
				commit, err := project.CommitOnBranch(ticket.Project.Path, args[1], ticket.Branch)
				if err != nil {
					return err
				}
				if ticket.Status == store.Running && ticket.Commit == commit {
					return refuseReportedCommit()
				}
				held, err := project.OnBranch(ticket.Project.Path, commit, ticket.Project.DefaultBranch)
				if err != nil {
					return err
				}
				if held {
					return refuseHeldCommit(ticket)
				}
				clean, err := project.MergesCleanly(ticket.Project.Path, commit, ticket.Project.DefaultBranch)
				if err != nil {
					return err
				}
				if !clean {
					return refuseConflict(ticket)
				}
				base, err := project.MergeBase(ticket.Project.Path, commit, ticket.Project.DefaultBranch)
				if err != nil {
					return err
				}
				session, err := callingSession(s, ticket)
				if err != nil {
					return err
				}
				instance, err := s.InstanceKey()
				if err != nil {
					return err
				}
				ref := project.ForInstance(instance).TicketRef(id)
				if err := project.KeepCommit(ticket.Project.Path, ref, commit); err != nil {
					return err
				}
				return s.FinishTicket(id, commit, base, session)
			})
		},
	})
}
