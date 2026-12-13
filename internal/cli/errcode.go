package cli

import (
	"errors"

	"github.com/alcubie/delegator/internal/project"
	"github.com/alcubie/delegator/internal/store"
)

// codeUnknown is the fallback for errors without a recognized sentinel.
const codeUnknown = 1

// Application error codes use a block of 100 per package so additions do not
// renumber other packages. Positive values avoid JSON-RPC's reserved protocol
// range (-32768 through -32000).
const (
	codeNoTitle = 100 + iota
	codeTwoBodies
	codeBodyAndNoBody
	codeNoBody
	codeEditTwoBodies
	codeEditorAndText
	codeEditNoForm
	codeNoProjectName
	codeProjectNameLineBreak
	codeProjectNameAndClear
	codeProjectArchived
	codeCommitConflicts
	codeDefaultBranchHoldsCommit
	codeGitIdentityNeedsInit
	codeGitIdentityPair
	codeGitIdentityValue
	codeCommitAlreadyReported
	codeDryRunNeedsInit
	codeNotReady
	codeAlreadyLanded
)

const (
	codeGitNotOnPath = 200 + iota
	codeNoCommit
	codeNotARepository
	codeUnknownCommit
	codeCommitNotOnBranch
	codeBranchNotMerged
	codeWorktreeDirty
	codeNoGitIdentity
	codeBranchMissing
	codeNotOnDefaultBranch
	codeMergeConflict
	codeMergeTimedOut
	codeGitTooOld
	codeCheckoutDirty
)

const (
	codeNewerDatabase = 300 + iota
	codeSelfDependency
	codeDependencyRing
	codeNoDependency
	codeNotQueued
	codeInvalidTicketStateChange
	codeNotMovable
	codeNotInTheSameList
	codeNoTicket
	codeNoRoom
	codeNoRun
	codeInvalidAgent
	codeNoProject
	codeTicketTwice
	codeMoveBeforeItself
	codeOneTicketUpOrDown
	codeBranchExists
)

// errorCodes maps CLI, project, and store errors to stable machine-readable
// codes.
var errorCodes = map[error]int{
	ErrNoTitle:                        codeNoTitle,
	errTwoBodies:                      codeTwoBodies,
	errBodyAndNoBody:                  codeBodyAndNoBody,
	errNoBody:                         codeNoBody,
	errEditTwoBodies:                  codeEditTwoBodies,
	errEditorAndText:                  codeEditorAndText,
	errEditNoForm:                     codeEditNoForm,
	errNoProjectName:                  codeNoProjectName,
	errProjectNameLineBreak:           codeProjectNameLineBreak,
	errProjectNameAndClear:            codeProjectNameAndClear,
	errGitIdentityNeedsInit:           codeGitIdentityNeedsInit,
	errDryRunNeedsInit:                codeDryRunNeedsInit,
	errGitIdentityPair:                codeGitIdentityPair,
	errGitIdentityValue:               codeGitIdentityValue,
	errProjectArchived:                codeProjectArchived,
	errCommitConflicts:                codeCommitConflicts,
	errDefaultBranchHoldsCommit:       codeDefaultBranchHoldsCommit,
	errCommitAlreadyReported:          codeCommitAlreadyReported,
	errNotReady:                       codeNotReady,
	errAlreadyLanded:                  codeAlreadyLanded,
	project.ErrGitNotOnPath:           codeGitNotOnPath,
	project.ErrNoCommit:               codeNoCommit,
	project.ErrUnknownCommit:          codeUnknownCommit,
	project.ErrCommitNotOnBranch:      codeCommitNotOnBranch,
	project.ErrBranchNotMerged:        codeBranchNotMerged,
	project.ErrBranchExists:           codeBranchExists,
	project.ErrWorktreeDirty:          codeWorktreeDirty,
	project.ErrNotARepository:         codeNotARepository,
	project.ErrNoGitIdentity:          codeNoGitIdentity,
	project.ErrBranchMissing:          codeBranchMissing,
	project.ErrNotOnDefaultBranch:     codeNotOnDefaultBranch,
	project.ErrMergeConflict:          codeMergeConflict,
	project.ErrMergeTimedOut:          codeMergeTimedOut,
	project.ErrGitTooOld:              codeGitTooOld,
	project.ErrCheckoutDirty:          codeCheckoutDirty,
	store.ErrNewerDatabase:            codeNewerDatabase,
	store.ErrSelfDependency:           codeSelfDependency,
	store.ErrDependencyRing:           codeDependencyRing,
	store.ErrNoDependency:             codeNoDependency,
	store.ErrNotQueued:                codeNotQueued,
	store.ErrInvalidTicketStateChange: codeInvalidTicketStateChange,
	store.ErrNotMovable:               codeNotMovable,
	store.ErrNotInTheSameList:         codeNotInTheSameList,
	store.ErrNoTicket:                 codeNoTicket,
	store.ErrNoRoom:                   codeNoRoom,
	store.ErrNoRun:                    codeNoRun,
	store.ErrInvalidAgent:             codeInvalidAgent,
	store.ErrNoProject:                codeNoProject,
	store.ErrTicketTwice:              codeTicketTwice,
	store.ErrMoveBeforeItself:         codeMoveBeforeItself,
	store.ErrOneTicketUpOrDown:        codeOneTicketUpOrDown,
}

// ErrorCode finds a recognized wrapped error, falling back to codeUnknown.
func ErrorCode(err error) int {
	for named, code := range errorCodes {
		if errors.Is(err, named) {
			return code
		}
	}
	return codeUnknown
}
