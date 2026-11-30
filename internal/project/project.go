// Package project provides repository metadata and worktree operations. It
// centralizes Git subprocess calls for delegator.
package project

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ErrGitNotOnPath shows that git is not installed on the PATH.
var ErrGitNotOnPath = errors.New("git is not on the PATH")

// ErrNoCommit shows that a repository has no commit, so it has no first commit
// to give it an identity.
var ErrNoCommit = errors.New("the repository has no commit")

// ErrUnknownCommit shows that a revision does not name a commit in the
// repository.
var ErrUnknownCommit = errors.New("git does not know the commit")

// ErrBranchExists shows that AddWorktree could not create its branch because
// the repository already has one with that name.
var ErrBranchExists = errors.New("the branch already exists")

// ErrCommitNotOnBranch shows that a branch does not contain the commit.
var ErrCommitNotOnBranch = errors.New("the ticket branch does not hold the commit")

// ErrBranchNotMerged shows that the branch it was checked against does not
// contain the ticket branch or an equivalent squash of all its changes.
var ErrBranchNotMerged = errors.New("branch not merged")

// ErrWorktreeDirty shows that a worktree has staged, unstaged, or untracked
// changes which acceptance would discard.
var ErrWorktreeDirty = errors.New("the worktree has uncommitted changes")

// ErrNotARepository shows that the path is not under git version control.
var ErrNotARepository = errors.New("the directory is not under git version control")

// ErrNoGitIdentity shows that Git cannot name the author of a commit.
var ErrNoGitIdentity = errors.New("git cannot name the author of a commit")

// gitEnv lists variables that override repository selection. Strip them
// before using git -C: hooks can set GIT_DIR and GIT_INDEX_FILE to relative
// paths that become invalid in another directory.
var gitEnv = []string{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_COMMON_DIR",
	"GIT_DIR",
	"GIT_INDEX_FILE",
	"GIT_OBJECT_DIRECTORY",
	"GIT_PREFIX",
	"GIT_WORK_TREE",
}

// Command builds a Git command in root with gitEnv variables removed. It is
// exported so test fixtures use the same environment handling as production
// calls.
func Command(root string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	cmd.Env = withoutGitEnv(os.Environ())
	return cmd
}

// withoutGitEnv returns env with each variable of gitEnv removed.
func withoutGitEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, pair := range env {
		if name, _, ok := strings.Cut(pair, "="); ok && slices.Contains(gitEnv, name) {
			continue
		}
		out = append(out, pair)
	}
	return out
}

// Root returns the primary checkout of the repository that holds the argument.
// It returns an error if the path is not in a git repository.
func Root(path string) (string, error) {
	gitDir, err := Command(path, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", ErrGitNotOnPath
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", ErrNotARepository
		}
		return "", err
	}

	return filepath.Dir(strings.TrimSuffix(string(gitDir), "\n")), nil
}

// commandOutput includes Git stderr in errors while preserving exec.ExitError
// for callers that inspect its type.
func commandOutput(cmd *exec.Cmd) ([]byte, error) {
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if stderr := strings.TrimRight(string(exitErr.Stderr), "\n"); stderr != "" {
				return nil, fmt.Errorf("%s: %w", stderr, err)
			}
		}
		return nil, err
	}
	return out, nil
}

// gitOutput runs Git in root and trims surrounding whitespace from its
// output. Callers interpret command failures.
func gitOutput(root string, args ...string) (string, error) {
	out, err := commandOutput(Command(root, args...))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// trunkNames lists common default branches for repositories without a remote.
// Prefer these over HEAD, which may point to a feature branch.
var trunkNames = []string{"main", "master"}

// DefaultBranch returns the base branch for ticket runs. It tries
// origin/HEAD, local main, local master, then the branch named by HEAD. The
// last fallback also works before the first commit.
func DefaultBranch(root string) (string, error) {
	if out, err := gitOutput(root, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		// Strip the remote name from the short ref, for example
		// origin/develop.
		return strings.TrimPrefix(out, "origin/"), nil
	}

	for _, name := range trunkNames {
		if _, err := gitOutput(root, "rev-parse", "--verify", "--quiet", "refs/heads/"+name); err == nil {
			return name, nil
		}
	}

	out, err := gitOutput(root, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", ErrGitNotOnPath
		}
		return "", err
	}
	return out, nil
}

// FirstCommit returns a root commit hash used to recognize projects after a
// directory move. Clones share this hash, so a match suggests a project
// identity but still requires user confirmation.
func FirstCommit(root string) (string, error) {
	out, err := gitOutput(root, "rev-list", "--max-parents=0", "HEAD")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", ErrGitNotOnPath
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", ErrNoCommit
		}
		return "", err
	}

	// Unrelated histories can have multiple root commits. Take the last
	// root in rev-list order.
	lines := strings.Split(out, "\n")
	return lines[len(lines)-1], nil
}

// AddWorktree creates a worktree at path and a new branch starting at from.
// It returns ErrBranchExists when the branch is already there.
func AddWorktree(root, path, branch, from string) error {
	_, err := gitOutput(root, "worktree", "add", "-b", branch, path, from)
	if err == nil {
		return nil
	}
	if _, verifyErr := gitOutput(root, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); verifyErr == nil {
		return fmt.Errorf("%w: %s", ErrBranchExists, branch)
	}
	return err
}

// Commit returns the short hash of one commit and the subject of its message.
// An error means git does not know the hash.
func Commit(root, hash string) (short, subject string, err error) {
	out, err := gitOutput(root, "show", "-s", "--format=%h%n%s", hash)
	if err != nil {
		return "", "", err
	}
	short, subject, _ = strings.Cut(out, "\n")
	return short, subject, nil
}

// ResolveCommit returns the full hash of the commit named by revision. An
// error means the repository does not hold a commit with that name.
func ResolveCommit(root, revision string) (string, error) {
	full, err := gitOutput(root, "rev-parse", "--verify", "--quiet", "--end-of-options", revision+"^{commit}")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", ErrGitNotOnPath
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", fmt.Errorf("%w: %s", ErrUnknownCommit, revision)
		}
		return "", err
	}
	return full, nil
}

// CommitOnBranch returns the full hash of the commit named by revision when
// branch contains it. It returns ErrUnknownCommit when revision names no
// commit, and ErrCommitNotOnBranch when the commit is outside branch.
func CommitOnBranch(root, revision, branch string) (string, error) {
	full, err := ResolveCommit(root, revision)
	if err != nil {
		return "", err
	}
	_, err = gitOutput(root, "merge-base", "--is-ancestor", full, "refs/heads/"+branch)
	if err == nil {
		return full, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return "", fmt.Errorf("%w: %s is not on %s", ErrCommitNotOnBranch, full, branch)
	}
	return "", err
}

// CommitsAbove counts the commits that HEAD holds and base does not, which is
// the number of commits above the merge base of the two.
func CommitsAbove(root, base string) (int, error) {
	out, err := gitOutput(root, "rev-list", "--count", base+"..HEAD")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

// RequireBranchMerged checks that into contains branch, either by ancestry or
// by a single commit with an equivalent patch for the entire branch. Partial
// squashes and squashes containing unrelated changes do not qualify.
func RequireBranchMerged(root, branch, into string) error {
	ref := "refs/heads/" + branch
	intoRef := "refs/heads/" + into
	merged, err := isAncestor(root, ref, intoRef)
	if err != nil {
		return err
	}
	if merged {
		return nil
	}

	equivalent, err := hasEquivalentSquash(root, ref, intoRef)
	if err != nil {
		return err
	}
	if equivalent {
		return nil
	}
	return fmt.Errorf("%w: %s is not in %s; use dg accept --force to accept it anyway", ErrBranchNotMerged, branch, into)
}

// MergesCleanly reports whether revision merges into the branch named by into
// without a conflict.
func MergesCleanly(root, revision, into string) (bool, error) {
	_, clean, err := mergeTree(root, revision, into)
	return clean, err
}

// mergeTree merges revision into the branch named by into in memory and gives
// the tree of the result, with clean false when the merge has a conflict.
// merge-tree writes the merged tree to the object database and leaves the
// worktree, the index and every ref as they were. Every failure of Git apart
// from the conflict stays an error, the way isAncestor keeps them apart.
func mergeTree(root, revision, into string) (tree string, clean bool, err error) {
	out, err := gitOutput(root, "merge-tree", "--write-tree", into, revision)
	if err == nil {
		tree, _, _ = strings.Cut(out, "\n")
		return tree, true, nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return "", false, ErrGitNotOnPath
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		// merge-tree gives status 1 both to a conflict and to an
		// argument it cannot merge, so a revision Git could not read
		// is told from a conflict here.
		for _, name := range []string{into, revision} {
			if _, err := ResolveCommit(root, name); err != nil {
				return "", false, err
			}
		}
		return "", false, nil
	}
	return "", false, err
}

// Landed reports whether commit has landed in the branch named by into: a
// merge of the commit into the branch, made in memory, gives the tree that the
// branch already has. A merge with a conflict has not landed. Every other
// failure of Git is an error.
func Landed(root, commit, into string) (bool, error) {
	tree, clean, err := mergeTree(root, commit, into)
	if err != nil || !clean {
		return false, err
	}
	have, err := gitOutput(root, "rev-parse", into+"^{tree}")
	if err != nil {
		return false, err
	}
	return tree == have, nil
}

// MergeBase returns the best common ancestor of revision and the branch named
// by into, or the empty string when the two share no history.
func MergeBase(root, revision, into string) (string, error) {
	out, err := gitOutput(root, "merge-base", into, revision)
	if err == nil {
		return out, nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return "", ErrGitNotOnPath
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		for _, name := range []string{into, revision} {
			if _, err := ResolveCommit(root, name); err != nil {
				return "", err
			}
		}
		return "", nil
	}
	return "", err
}

// TicketTip returns the newest tip of the ticket branch that the local
// repository holds: the tip of the local branch, or the tip of its upstream
// when the local tip is an ancestor of it. A tip counts only when recorded is
// its ancestor, and recorded is the answer when no tip counts. It doesn't run
// git fetch.
func TicketTip(root, branch, recorded string) (string, error) {
	local, err := branchTip(root, "refs/heads/"+branch, recorded)
	if err != nil {
		return "", err
	}
	upstreamName := "refs/remotes/origin/" + branch
	if name, err := gitOutput(root, "rev-parse", "--symbolic-full-name", branch+"@{upstream}"); err == nil && name != "" {
		upstreamName = name
	}
	upstream, err := branchTip(root, upstreamName, recorded)
	if err != nil {
		return "", err
	}
	switch {
	case local == "" && upstream == "":
		return recorded, nil
	case local == "":
		return upstream, nil
	case upstream == "":
		return local, nil
	}
	behind, err := isAncestor(root, local, upstream)
	if err != nil {
		return "", err
	}
	if behind {
		return upstream, nil
	}
	return local, nil
}

// branchTip returns the commit that ref names when recorded is its ancestor,
// and the empty string when ref is missing or doesn't contain recorded.
func branchTip(root, ref, recorded string) (string, error) {
	tip, err := gitOutput(root, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", ErrGitNotOnPath
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", nil
		}
		return "", err
	}
	contains, err := isAncestor(root, recorded, tip)
	if err != nil || !contains {
		return "", err
	}
	return tip, nil
}

// InstanceNames builds every name that an instance of Delegator writes into a project
// repository. Each name carries the key of the instance, so that two data
// directories at work in one repository never write the same name.
type InstanceNames struct {
	instance string
}

// ForInstance returns the names of the instance with the given key.
func ForInstance(instance string) InstanceNames {
	return InstanceNames{instance: instance}
}

// TicketRef returns the ref that keeps the finished commit of a ticket.
func (n InstanceNames) TicketRef(id int64) string {
	return fmt.Sprintf("refs/delegator/%s/tickets/%d", n.instance, id)
}

// KeepCommit points ref at commit, so that Git doesn't prune the commit after
// the ticket branch is deleted.
func KeepCommit(root, ref, commit string) error {
	_, err := commandOutput(Command(root, "update-ref", ref, commit))
	if errors.Is(err, exec.ErrNotFound) {
		return ErrGitNotOnPath
	}
	return err
}

// RequireCleanWorktree checks tracked changes and all non-ignored untracked
// files. Git reports inspection failures separately from a dirty result.
func RequireCleanWorktree(path string) error {
	status, err := gitOutput(path, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("%w; use dg accept --force to accept it anyway", ErrWorktreeDirty)
	}
	return nil
}

// OnBranch reports whether the commit is the tip of the branch or an ancestor
// of it.
func OnBranch(root, revision, branch string) (bool, error) {
	return isAncestor(root, revision, "refs/heads/"+branch)
}

// isAncestor gives exit status 1 its documented meaning and preserves every
// other failure from Git.
func isAncestor(root, ancestor, descendant string) (bool, error) {
	_, err := gitOutput(root, "merge-base", "--is-ancestor", ancestor, descendant)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return false, ErrGitNotOnPath
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

// hasEquivalentSquash compares the full branch diff with each commit added to
// into since the merge base. A match must cover all branch changes.
func hasEquivalentSquash(root, branch, into string) (bool, error) {
	base, err := gitOutput(root, "merge-base", branch, into)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return false, nil
		}
		return false, err
	}
	want, err := stablePatchID(root, "diff", base, branch)
	if err != nil || want == "" {
		return false, err
	}

	commits, err := gitOutput(root, "rev-list", "--no-merges", base+".."+into)
	if err != nil {
		return false, err
	}
	if commits == "" {
		return false, nil
	}
	for _, commit := range strings.Split(commits, "\n") {
		got, err := stablePatchID(root, "show", commit)
		if err != nil {
			return false, err
		}
		if got == want {
			return true, nil
		}
	}
	return false, nil
}

// stablePatchID returns Git's stable identity for a tree-to-tree diff or one
// commit. Rename detection and external diff drivers are disabled so the same
// repository content gives the same patch in both forms.
func stablePatchID(root, form string, revisions ...string) (string, error) {
	args := []string{form, "--no-ext-diff", "--no-textconv", "--binary", "--full-index", "--no-renames"}
	if form == "show" {
		args = append(args, "--root", "--format=")
	}
	patch, err := commandOutput(Command(root, append(args, revisions...)...))
	if err != nil {
		return "", err
	}

	cmd := Command(root, "patch-id", "--stable")
	cmd.Stdin = bytes.NewReader(patch)
	out, err := commandOutput(cmd)
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return "", nil
	}
	return fields[0], nil
}

// RemoveWorktree removes the worktree and its Git registration. Unless force
// is true, Git refuses to remove uncommitted changes.
func RemoveWorktree(root, path string, force bool) error {
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	_, err := gitOutput(root, append(args, path)...)
	return err
}

// Init makes dir a repository with a commit. It runs git init in a directory
// outside version control, and commits every file that .gitignore leaves in
// when the repository has no commit. A repository with a commit is left as it
// is. It returns ErrNoGitIdentity, before it changes anything, when a change
// needs a commit and Git cannot name its author.
func Init(dir string) error {
	return InitWithIdentity(dir, "", "")
}

// InitWithIdentity does what Init does. When Git cannot name an author and
// name or email is not empty, it first saves each value that Git lacks with
// git config --global, and it leaves a name or an email that Git already has
// as it is.
func InitWithIdentity(dir, name, email string) error {
	plan, err := planInit(dir, name, email)
	if err != nil {
		return err
	}
	for _, args := range plan.identity {
		if _, err := gitOutput(plan.root, args...); err != nil {
			return err
		}
	}
	if len(plan.identity) > 0 || plan.identityMissing {
		if _, err := gitOutput(plan.root, "var", "GIT_AUTHOR_IDENT"); err != nil {
			return ErrNoGitIdentity
		}
	}
	for _, args := range plan.commands {
		if _, err := gitOutput(plan.root, args...); err != nil {
			return err
		}
	}
	return nil
}

// InitSteps lists, in order, the Git commands that InitWithIdentity would run
// for dir, each written as a person would type it inside the folder. It
// changes nothing, and it doesn't refuse when Git cannot name an author.
func InitSteps(dir, name, email string) ([]string, error) {
	plan, err := planInit(dir, name, email)
	if err != nil {
		return nil, err
	}
	steps := []string{}
	for _, args := range append(append([][]string{}, plan.identity...), plan.commands...) {
		steps = append(steps, shellCommand(append([]string{"git"}, args...)))
	}
	return steps, nil
}

type initPlan struct {
	root            string
	identity        [][]string
	identityMissing bool
	commands        [][]string
}

func planInit(dir, name, email string) (initPlan, error) {
	root, err := Root(dir)
	notRepository := errors.Is(err, ErrNotARepository)
	switch {
	case notRepository:
		root = dir
	case err != nil:
		return initPlan{}, err
	default:
		if _, err := FirstCommit(root); err == nil {
			return initPlan{root: root}, nil
		} else if !errors.Is(err, ErrNoCommit) {
			return initPlan{}, err
		}
	}
	plan := initPlan{root: root}
	if _, err := gitOutput(root, "var", "GIT_AUTHOR_IDENT"); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return initPlan{}, ErrGitNotOnPath
		}
		plan.identityMissing = true
		plan.identity = identitySteps(root, name, email)
	}
	if notRepository {
		plan.commands = append(plan.commands, []string{"init"})
	}
	plan.commands = append(plan.commands,
		[]string{"add", "--all"},
		[]string{"commit", "--allow-empty", "--message", "Initial commit"})
	return plan, nil
}

func identitySteps(root, name, email string) [][]string {
	var steps [][]string
	for _, field := range []struct{ key, value string }{{"user.name", name}, {"user.email", email}} {
		if field.value == "" {
			continue
		}
		if have, _ := gitOutput(root, "config", field.key); have != "" {
			continue
		}
		steps = append(steps, []string{"config", "--global", field.key, field.value})
	}
	return steps
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

func shellCommand(words []string) string {
	quoted := make([]string, len(words))
	for i, word := range words {
		if shellSafe.MatchString(word) {
			quoted[i] = word
		} else {
			quoted[i] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
		}
	}
	return strings.Join(quoted, " ")
}
