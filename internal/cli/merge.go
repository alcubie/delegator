package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/alcubie/delegator/internal/config"
	"github.com/alcubie/delegator/internal/project"
	"github.com/alcubie/delegator/internal/run"
	"github.com/alcubie/delegator/internal/store"
)

var errNotReady = errors.New("the ticket is not ready")

var errAlreadyLanded = errors.New("the ticket change has already landed")

// mergeCommand merges the local branch of a ready ticket into the default
// branch. The ticket stays ready, so the landed check reports it as merged and
// the person accepts it. It doesn't push.
func mergeCommand(dataDir *string, cfg *config.Config, commandPath string) *cobra.Command {
	return rpcOperationCommand("merge", &cobra.Command{
		Use:   "merge <id>",
		Short: "Merge a ready ticket into the default branch.",
		Long: "Merge the branch of a ready ticket into the default branch of its project, which must be checked " +
			"out in the project directory. The merge uses the Git configuration of the person and doesn't push. " +
			"The ticket stays ready; accept it afterwards.",
		Example: fmt.Sprintf("  %s 42", commandPath),
		Args:    cobra.ExactArgs(1),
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
				if err := mergeTicket(s, ticket); err != nil {
					return err
				}
				return writeValue(cmd.OutOrStdout(), ticketID{ID: id}, false, func(io.Writer) {})
			})
		},
	})
}

func mergeTicket(s *store.Store, ticket store.Ticket) error {
	if err := mergeStateRefusal(s, ticket); err != nil {
		return err
	}
	if err := project.RequireGit(); err != nil {
		return err
	}
	path, into := ticket.Project.Path, ticket.Project.DefaultBranch
	if err := withMergeAdvice(project.Merge(path, ticket.Branch, into), ticket); err != nil {
		return err
	}
	commit, err := project.ResolveCommit(path, into)
	if err != nil {
		return err
	}
	return s.AddEvent(ticket.ID, store.EventMerge, map[string]string{"into": into, "commit": commit})
}

// mergeRefusal returns why a ticket can't merge, whatever the state of the
// project checkout, or nil. The merge action of ticket.show asks it, and dg
// ticket merge enforces the same rule: mergeStateRefusal, then project.Merge.
func mergeRefusal(s *store.Store, ticket store.Ticket) error {
	if err := mergeStateRefusal(s, ticket); err != nil {
		return err
	}
	path, branch, into := ticket.Project.Path, ticket.Branch, ticket.Project.DefaultBranch
	return withMergeAdvice(project.CheckMergeable(path, branch, into), ticket)
}

// mergeAction is the merge entry of the actions of ticket.show. It applies to
// a ready ticket with a commit, and mergeRefusal gives the reason it isn't
// available.
func mergeAction(s *store.Store, ticket store.Ticket) actionJSON {
	applicable := ticket.Status == store.Ready && ticket.Commit != ""
	refusal := mergeRefusal(s, ticket)
	if !applicable && refusal == nil {
		refusal = errors.New("the ticket has no commit to merge")
	}
	if refusal != nil {
		return actionJSON{Applicable: applicable, Reason: nullable(refusal.Error())}
	}
	return actionJSON{Applicable: true, Available: true}
}

func mergeStateRefusal(s *store.Store, ticket store.Ticket) error {
	branch, into := ticket.Branch, ticket.Project.DefaultBranch
	if ticket.Status != store.Ready {
		return fmt.Errorf("%w: it is %s; only a ready ticket merges", errNotReady, ticket.Status)
	}
	landed, failure, err := run.LandedCheck(s, ticket.ID)
	if err != nil {
		return err
	}
	if failure != nil {
		return fmt.Errorf("could not check whether %s is in %s: %w", branch, into, failure)
	}
	if landed != nil && *landed {
		return fmt.Errorf("%w: %s is in %s; run dg ticket accept %d", errAlreadyLanded, branch, into, ticket.ID)
	}
	return nil
}

// withMergeAdvice adds to a refusal of the merge what the person does in a
// terminal. The wrapped error keeps its code.
func withMergeAdvice(err error, ticket store.Ticket) error {
	branch, into, path := ticket.Branch, ticket.Project.DefaultBranch, ticket.Project.Path
	var advice string
	switch {
	case err == nil:
		return nil
	case errors.Is(err, project.ErrBranchMissing):
		advice = fmt.Sprintf("restore the branch %s in %s, then merge again", branch, path)
	case errors.Is(err, project.ErrNotOnDefaultBranch):
		advice = fmt.Sprintf("run git switch %s in %s, then merge again", into, path)
	case errors.Is(err, project.ErrCheckoutDirty):
		advice = fmt.Sprintf("commit or stash those changes in %s, then merge again", path)
	case errors.Is(err, project.ErrMergeConflict):
		advice = fmt.Sprintf("in %s run git merge %s, correct the conflicts and commit", path, branch)
	case errors.Is(err, project.ErrMergeTimedOut):
		advice = fmt.Sprintf("in %s run git merge %s", path, branch)
	default:
		return err
	}
	return fmt.Errorf("%w; %s", err, advice)
}
