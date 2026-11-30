package project

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Use Command to strip inherited Git environment overrides. Tests can run
// inside a pre-commit hook, where GIT_DIR and GIT_INDEX_FILE would otherwise
// redirect fixture operations into the user's repository despite git -C.
func initRepo(t *testing.T, dir string) {
	t.Helper()
	if _, err := Command(dir, "init").Output(); err != nil {
		t.Fatal(err)
	}
}

func useIdentity(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

func withoutIdentity(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "user.useConfigOnly")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	identity := []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "EMAIL"}
	for _, name := range identity {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
}

func committedFiles(t *testing.T, dir string) string {
	t.Helper()
	out, err := Command(dir, "ls-tree", "-r", "--name-only", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestInitMakesAFolderARepositoryWithEveryFileCommitted(t *testing.T) {
	useIdentity(t)
	dir := t.TempDir()
	writeFile(t, dir, "a.txt", "a")
	writeFile(t, dir, "skip.log", "x")
	writeFile(t, dir, ".gitignore", "*.log\n")

	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	if got := committedFiles(t, dir); got != ".gitignore\na.txt" {
		t.Errorf("committed files = %q", got)
	}
	subject, err := Command(dir, "log", "-1", "--format=%s").Output()
	if err != nil || strings.TrimSpace(string(subject)) != "Initial commit" {
		t.Errorf("subject = %q, %v", subject, err)
	}
}

func TestInitCommitsAnEmptyFolderEmpty(t *testing.T) {
	useIdentity(t)
	dir := t.TempDir()
	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	if got := committedFiles(t, dir); got != "" {
		t.Errorf("committed files = %q, want none", got)
	}
}

func TestInitCommitsARepositoryWithoutACommit(t *testing.T) {
	useIdentity(t)
	dir := t.TempDir()
	initRepo(t, dir)
	writeFile(t, dir, "a.txt", "a")
	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	if got := committedFiles(t, dir); got != "a.txt" {
		t.Errorf("committed files = %q", got)
	}
}

func TestInitLeavesARepositoryWithACommitAsItIs(t *testing.T) {
	useIdentity(t)
	dir := t.TempDir()
	initRepo(t, dir)
	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	before, err := FirstCommit(dir)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "new.txt", "n")
	withoutIdentity(t)
	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	if got := committedFiles(t, dir); got != "" {
		t.Errorf("committed files = %q, want none", got)
	}
	if after, _ := FirstCommit(dir); after != before {
		t.Errorf("first commit = %s, want %s", after, before)
	}
}

func TestInitRefusesWithoutAnIdentityAndLeavesTheFolderUntouched(t *testing.T) {
	withoutIdentity(t)
	dir := t.TempDir()
	writeFile(t, dir, "a.txt", "a")
	if err := Init(dir); !errors.Is(err, ErrNoGitIdentity) {
		t.Fatalf("err = %v, want %v", err, ErrNoGitIdentity)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
		t.Errorf(".git stat err = %v, want not exist", err)
	}
}

func TestRootFindsTheRoot(t *testing.T) {
	dir := t.TempDir()
	initRepo(t, dir)
	result, err := Root(dir)
	if err != nil {
		t.Fatal(err)
	}

	if result != dir {
		t.Errorf("result = %s, want = %s", result, dir)
	}

	subdir := filepath.Join(dir, "subdir")
	if err := os.Mkdir(subdir, 0o700); err != nil {
		t.Fatal(err)
	}
	result, err = Root(subdir)
	if err != nil {
		t.Fatal(err)
	}
	if result != dir {
		t.Errorf("result = %s, want = %s", result, dir)
	}
}

func TestRootOfALinkedWorktreeFindsThePrimaryCheckout(t *testing.T) {
	primary := t.TempDir()
	initRepo(t, primary)
	commitIn(t, primary)
	linked := filepath.Join(t.TempDir(), "linked")
	gitIn(t, primary, "worktree", "add", "-b", "linked", linked)
	t.Cleanup(func() { gitIn(t, primary, "worktree", "remove", "--force", linked) })

	got, err := Root(linked)
	if err != nil {
		t.Fatal(err)
	}
	if got != primary {
		t.Errorf("Root(linked worktree) = %q, want primary checkout %q", got, primary)
	}
}

func TestRootErrorsOutsideARepository(t *testing.T) {
	dir := t.TempDir()
	_, err := Root(dir)
	if !errors.Is(err, ErrNotARepository) {
		t.Errorf("err = %v, want %v", err, ErrNotARepository)
	}
}

func TestRootErrorsWhenGitNotOnPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", "")
	_, err := Root(dir)
	if !errors.Is(err, ErrGitNotOnPath) {
		t.Errorf("err = %v, want %v", err, ErrGitNotOnPath)
	}
}

func TestRootWithDirectoryWithTrailingSpace(t *testing.T) {
	dir := t.TempDir()
	spaceDir := filepath.Join(dir, "dir-with-space ")
	if err := os.Mkdir(spaceDir, 0o700); err != nil {
		t.Fatal(err)
	}

	initRepo(t, spaceDir)
	result, err := Root(spaceDir)
	if err != nil {
		t.Fatal(err)
	}
	if result != spaceDir {
		t.Errorf("result = %s, want = %s", result, spaceDir)
	}
}

// gitIn runs Git in dir and fails the test on error.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := Command(dir, args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// commitIn creates an empty commit so the branch has a ref, with identity
// independent of user configuration.
func commitIn(t *testing.T, dir string) {
	t.Helper()
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"commit", "--allow-empty", "-q", "-m", "first")
}

// trunkRepo uses a branch other than main or master to distinguish
// DefaultBranch fallbacks.
func trunkRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "trunk")
	return dir
}

func TestDefaultBranchTakesOriginHeadFirst(t *testing.T) {
	dir := trunkRepo(t)
	// A local main proves origin/HEAD wins over both main and the current
	// branch.
	commitIn(t, dir)
	gitIn(t, dir, "branch", "main")
	gitIn(t, dir, "remote", "add", "origin", "https://example.invalid/r.git")
	gitIn(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")

	got, err := DefaultBranch(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != "develop" {
		t.Errorf("DefaultBranch = %q, want %q", got, "develop")
	}
}

func TestDefaultBranchTakesMasterWhenThereIsNoMain(t *testing.T) {
	dir := trunkRepo(t)
	commitIn(t, dir)
	gitIn(t, dir, "branch", "master")

	got, err := DefaultBranch(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != "master" {
		t.Errorf("DefaultBranch = %q, want %q", got, "master")
	}
}

func TestDefaultBranchTakesMainBeforeMaster(t *testing.T) {
	dir := trunkRepo(t)
	commitIn(t, dir)
	// Create master first to rule out incidental branch ordering.
	gitIn(t, dir, "branch", "master")
	gitIn(t, dir, "branch", "main")

	got, err := DefaultBranch(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != "main" {
		t.Errorf("DefaultBranch = %q, want %q", got, "main")
	}
}

func TestDefaultBranchTakesTheBranchOfHeadLast(t *testing.T) {
	// The repository has no remote, no main, no master, and no commit.
	dir := trunkRepo(t)

	got, err := DefaultBranch(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != "trunk" {
		t.Errorf("DefaultBranch = %q, want %q", got, "trunk")
	}
}

// gitLine runs one git command in dir and returns its output with no final
// newline. It stops the test if git gives an error.
func gitLine(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := Command(dir, args...).Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

func TestFirstCommitGivesTheCommitWithNoParent(t *testing.T) {
	dir := trunkRepo(t)
	commitIn(t, dir)
	want := gitLine(t, dir, "rev-parse", "HEAD")
	// A second commit distinguishes HEAD from the root commit.
	commitIn(t, dir)

	got, err := FirstCommit(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("FirstCommit = %q, want %q", got, want)
	}
}

func TestFirstCommitWhenTheRepositoryHasNoCommit(t *testing.T) {
	dir := trunkRepo(t)

	_, err := FirstCommit(dir)
	if !errors.Is(err, ErrNoCommit) {
		t.Errorf("err = %v, want %v", err, ErrNoCommit)
	}
}

// commitAt makes one empty commit with a known date. rev-list gives the newest
// commit first, so the date controls the order of its result.
func commitAt(t *testing.T, dir, date string) {
	t.Helper()
	cmd := Command(dir, "-c", "user.email=test@example.com",
		"-c", "user.name=Test", "commit", "--allow-empty", "-q", "-m", "commit")
	cmd.Env = append(cmd.Env, "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v: %s", err, out)
	}
}

// Merging an unrelated, newer root must preserve the original root selection.
func TestFirstCommitWithTwoHistoriesGivesTheOlder(t *testing.T) {
	dir := trunkRepo(t)
	commitAt(t, dir, "2020-01-01T00:00:00Z")
	want := gitLine(t, dir, "rev-parse", "HEAD")

	// An orphan branch starts a history that has no relation to the first one.
	gitIn(t, dir, "checkout", "-q", "--orphan", "second")
	commitAt(t, dir, "2021-01-01T00:00:00Z")
	gitIn(t, dir, "checkout", "-q", "trunk")
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"merge", "-q", "--allow-unrelated-histories", "-m", "merge", "second")

	got, err := FirstCommit(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("FirstCommit = %q, want %q", got, want)
	}
}

// Hook-relative GIT_DIR and GIT_INDEX_FILE must not reach Git in another
// directory.
func TestRootIgnoresTheGitEnvironmentOfTheCaller(t *testing.T) {
	dir := t.TempDir()
	initRepo(t, dir)
	sub := filepath.Join(dir, "subdir")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", ".git")
	t.Setenv("GIT_INDEX_FILE", ".git/index")

	got, err := Root(sub)
	if err != nil {
		t.Fatal(err)
	}
	if got != dir {
		t.Errorf("root = %s, want %s", got, dir)
	}
}

// Git stderr must survive error wrapping for users to see the failure reason.
func TestGitOutputGivesTheStderrOfGit(t *testing.T) {
	dir := trunkRepo(t)

	_, err := gitOutput(dir, "rev-parse", "--verify", "nosuchref")
	if err == nil {
		t.Fatal("err = nil, want an error")
	}
	if !strings.Contains(err.Error(), "Needed a single revision") {
		t.Errorf("err = %v, want the text git wrote", err)
	}
	if strings.Contains(err.Error(), "\n") {
		t.Errorf("err = %q, want no newline from the end of the stderr", err)
	}
}

// A quiet Git failure must still report its exit status.
func TestGitOutputWithNoStderrStillGivesAnError(t *testing.T) {
	dir := trunkRepo(t)

	_, err := gitOutput(dir, "rev-parse", "--verify", "--quiet", "refs/heads/nope")
	if err == nil {
		t.Fatal("err = nil, want an error")
	}
	if err.Error() == "" {
		t.Error("err.Error() = empty, want the text of the exit status")
	}
	if strings.HasPrefix(err.Error(), ":") {
		t.Errorf("err = %q, want no empty stderr in front of the status", err)
	}
}

// Preserve exec.ExitError and its exit code through wrapping.
func TestGitOutputKeepsTheExitError(t *testing.T) {
	dir := trunkRepo(t)

	_, err := gitOutput(dir, "rev-parse", "--verify", "nosuchref")
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("err = %v, want an *exec.ExitError under it", err)
	}
	if exitErr.ExitCode() != 128 {
		t.Errorf("exit code = %d, want 128", exitErr.ExitCode())
	}
}

// commitFile writes and commits one file on the branch that is checked out.
func commitFile(t *testing.T, dir, name, content, message string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", name)
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"commit", "-q", "-m", message)
}

// mergedBranch makes a branch with one content change and leaves trunk checked
// out. A test can then choose how, or whether, to put that change into HEAD.
func mergedBranch(t *testing.T) (string, string) {
	t.Helper()
	dir := trunkRepo(t)
	commitIn(t, dir)
	gitIn(t, dir, "checkout", "-q", "-b", "ticket")
	commitFile(t, dir, "ticket.txt", "the complete ticket\n", "ticket work")
	gitIn(t, dir, "checkout", "-q", "trunk")
	return dir, "ticket"
}

func TestRequireBranchMergedAcceptsAnOrdinaryMerge(t *testing.T) {
	dir, branch := mergedBranch(t)
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"merge", "-q", "--no-ff", "-m", "merge ticket", branch)

	if err := RequireBranchMerged(dir, branch, "trunk"); err != nil {
		t.Fatal(err)
	}
}

func TestRequireBranchMergedAcceptsAMergeWhileAnotherBranchIsCheckedOut(t *testing.T) {
	dir, branch := mergedBranch(t)
	gitIn(t, dir, "branch", "feature")
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"merge", "-q", "--no-ff", "-m", "merge ticket", branch)
	gitIn(t, dir, "checkout", "-q", "feature")

	if err := RequireBranchMerged(dir, branch, "trunk"); err != nil {
		t.Fatal(err)
	}
}

func TestRequireBranchMergedRefusesAnUnmergedBranch(t *testing.T) {
	dir, branch := mergedBranch(t)

	err := RequireBranchMerged(dir, branch, "trunk")
	if !errors.Is(err, ErrBranchNotMerged) {
		t.Fatalf("err = %v, want ErrBranchNotMerged", err)
	}
	if !strings.Contains(err.Error(), "--force") {
		t.Errorf("err = %q, want the force override", err)
	}
}

// Ticket 597: the checkout was on a feature branch, the ticket branch reached
// only that branch, and accept closed the ticket although the branch the next
// worktree starts from did not hold the work.
func TestRequireBranchMergedRefusesAMergeIntoOnlyTheCheckedOutBranch(t *testing.T) {
	dir, branch := mergedBranch(t)
	gitIn(t, dir, "checkout", "-q", "-b", "feature")
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"merge", "-q", "--no-ff", "-m", "merge ticket", branch)

	err := RequireBranchMerged(dir, branch, "trunk")
	if !errors.Is(err, ErrBranchNotMerged) {
		t.Fatalf("err = %v, want ErrBranchNotMerged", err)
	}
	if !strings.Contains(err.Error(), "trunk") {
		t.Errorf("err = %q, want the branch it checked", err)
	}
}

func TestRequireBranchMergedAcceptsAnEquivalentSquash(t *testing.T) {
	dir, branch := mergedBranch(t)
	gitIn(t, dir, "checkout", "-q", branch)
	commitFile(t, dir, "second.txt", "the other part\n", "more ticket work")
	gitIn(t, dir, "checkout", "-q", "trunk")
	gitIn(t, dir, "merge", "-q", "--squash", "--ff", branch)
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"commit", "-q", "-m", "squash ticket")

	if err := RequireBranchMerged(dir, branch, "trunk"); err != nil {
		t.Fatal(err)
	}
}

func TestRequireBranchMergedAcceptsAnEquivalentSquashWhileAnotherBranchIsCheckedOut(t *testing.T) {
	dir, branch := mergedBranch(t)
	gitIn(t, dir, "checkout", "-q", branch)
	commitFile(t, dir, "second.txt", "the other part\n", "more ticket work")
	gitIn(t, dir, "checkout", "-q", "trunk")
	gitIn(t, dir, "branch", "feature")
	gitIn(t, dir, "merge", "-q", "--squash", "--ff", branch)
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"commit", "-q", "-m", "squash ticket")
	gitIn(t, dir, "checkout", "-q", "feature")

	if err := RequireBranchMerged(dir, branch, "trunk"); err != nil {
		t.Fatal(err)
	}
}

// The recovery from ticket 597: the branch sits in the feature branch that the
// checkout has open and reaches the default branch as a squash. The merge base
// that the squash has to cover is the one with the default branch, so the
// commits already in the checkout do not hide it.
func TestRequireBranchMergedAcceptsASquashWhenTheCheckoutHoldsTheBranchToo(t *testing.T) {
	dir, branch := mergedBranch(t)
	gitIn(t, dir, "checkout", "-q", branch)
	commitFile(t, dir, "second.txt", "the other part\n", "more ticket work")
	gitIn(t, dir, "checkout", "-q", "-b", "feature", "trunk")
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"merge", "-q", "--no-ff", "-m", "merge ticket", branch)
	gitIn(t, dir, "checkout", "-q", "trunk")
	gitIn(t, dir, "merge", "-q", "--squash", "--ff", branch)
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"commit", "-q", "-m", "squash ticket")
	gitIn(t, dir, "checkout", "-q", "feature")

	if err := RequireBranchMerged(dir, branch, "trunk"); err != nil {
		t.Fatal(err)
	}
}

func TestRequireBranchMergedRefusesOnlyPartOfTheChange(t *testing.T) {
	dir, branch := mergedBranch(t)
	gitIn(t, dir, "checkout", "-q", branch)
	commitFile(t, dir, "second.txt", "the other part\n", "more ticket work")
	gitIn(t, dir, "checkout", "-q", "trunk")
	commitFile(t, dir, "ticket.txt", "the complete ticket\n", "only one part")

	if err := RequireBranchMerged(dir, branch, "trunk"); !errors.Is(err, ErrBranchNotMerged) {
		t.Fatalf("err = %v, want ErrBranchNotMerged", err)
	}
}

func TestRequireBranchMergedRefusesTheChangeBundledWithOtherWork(t *testing.T) {
	dir, branch := mergedBranch(t)
	if err := os.WriteFile(filepath.Join(dir, "ticket.txt"), []byte("the complete ticket\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other.txt"), []byte("unrelated\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "ticket.txt", "other.txt")
	gitIn(t, dir, "-c", "user.email=test@example.com", "-c", "user.name=Test",
		"commit", "-q", "-m", "ticket and other work")

	if err := RequireBranchMerged(dir, branch, "trunk"); !errors.Is(err, ErrBranchNotMerged) {
		t.Fatalf("err = %v, want ErrBranchNotMerged", err)
	}
}

// Tickets run in parallel, so the default branch takes the work of other
// tickets while one is in work. A change of another file is the ordinary case
// and lands on top of it.
func TestMergesCleanlyWithAChangeOfAnotherFile(t *testing.T) {
	dir, branch := mergedBranch(t)
	commitFile(t, dir, "other.txt", "the work of another ticket\n", "other ticket work")

	clean, err := MergesCleanly(dir, branch, "trunk")
	if err != nil {
		t.Fatal(err)
	}
	if !clean {
		t.Error("the branch does not merge although it changes another file")
	}
}

func TestMergesCleanlyWithAChangeOfTheSameLine(t *testing.T) {
	dir, branch := mergedBranch(t)
	commitFile(t, dir, "ticket.txt", "the work of another ticket\n", "other ticket work")

	clean, err := MergesCleanly(dir, branch, "trunk")
	if err != nil {
		t.Fatal(err)
	}
	if clean {
		t.Error("the branch merges although it changes the line that trunk changed")
	}
}

// The branch is ahead of a default branch that nothing moved, which merges as
// a fast-forward.
func TestMergesCleanlyWhenTheDefaultBranchDidNotMove(t *testing.T) {
	dir, branch := mergedBranch(t)

	clean, err := MergesCleanly(dir, branch, "trunk")
	if err != nil {
		t.Fatal(err)
	}
	if !clean {
		t.Error("the branch does not merge into a trunk that did not move")
	}
}

// merge-tree gives a revision it cannot read the status it gives a conflict,
// so a name that Git does not know must not be reported as work that fails to
// merge.
func TestMergesCleanlyWithARevisionGitCannotFind(t *testing.T) {
	dir := trunkRepo(t)
	commitIn(t, dir)

	clean, err := MergesCleanly(dir, "missing", "trunk")
	if clean {
		t.Error("a revision that Git cannot find merges")
	}
	if !errors.Is(err, ErrUnknownCommit) {
		t.Fatalf("err = %v, want ErrUnknownCommit", err)
	}
}

// Unrelated histories are a refusal of Git rather than a conflict of the work,
// and the caller must be able to tell the two apart.
func TestMergesCleanlyPreservesOtherGitFailures(t *testing.T) {
	dir := trunkRepo(t)
	commitIn(t, dir)
	gitIn(t, dir, "checkout", "-q", "--orphan", "unrelated")
	commitFile(t, dir, "unrelated.txt", "the work of another history\n", "unrelated work")

	clean, err := MergesCleanly(dir, "unrelated", "trunk")
	if clean {
		t.Error("a branch of an unrelated history merges")
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 128 {
		t.Fatalf("err = %v, want Git exit status 128", err)
	}
}

// Exit status 1 from --is-ancestor means only that the branch is not an
// ancestor. Every other Git failure must stay distinguishable from that normal
// negative answer.
func TestRequireBranchMergedPreservesOtherGitFailures(t *testing.T) {
	dir := trunkRepo(t)
	commitIn(t, dir)

	err := RequireBranchMerged(dir, "missing", "trunk")
	if errors.Is(err, ErrBranchNotMerged) {
		t.Fatalf("err = %v, want the Git failure", err)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 128 {
		t.Fatalf("err = %v, want Git exit status 128", err)
	}
}

func TestAddWorktreeReturnsErrBranchExistsForATakenBranch(t *testing.T) {
	dir := trunkRepo(t)
	commitIn(t, dir)
	gitIn(t, dir, "branch", "taken")

	err := AddWorktree(dir, filepath.Join(t.TempDir(), "wt"), "taken", "trunk")

	if !errors.Is(err, ErrBranchExists) {
		t.Errorf("err = %v, want ErrBranchExists", err)
	}
}

func TestAddWorktreeFromABadRevisionIsNotErrBranchExists(t *testing.T) {
	dir := trunkRepo(t)
	commitIn(t, dir)

	err := AddWorktree(dir, filepath.Join(t.TempDir(), "wt"), "fresh", "nope")

	if err == nil || errors.Is(err, ErrBranchExists) {
		t.Errorf("err = %v, want an error other than ErrBranchExists", err)
	}
}

func TestMergeBaseGivesTheCommitTheBranchStartedFrom(t *testing.T) {
	dir, branch := mergedBranch(t)
	want := gitLine(t, dir, "rev-parse", "trunk")
	commitFile(t, dir, "other.txt", "the work of another ticket\n", "other ticket work")

	got, err := MergeBase(dir, branch, "trunk")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("base = %q, want %q", got, want)
	}
}

func TestMergeBaseGivesNothingWithoutSharedHistory(t *testing.T) {
	dir, _ := mergedBranch(t)
	gitIn(t, dir, "checkout", "-q", "--orphan", "unrelated")
	commitFile(t, dir, "unrelated.txt", "no shared history\n", "unrelated")
	unrelated := gitLine(t, dir, "rev-parse", "HEAD")
	gitIn(t, dir, "checkout", "-q", "trunk")

	got, err := MergeBase(dir, unrelated, "trunk")
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Errorf("base = %q, want none", got)
	}
}

func TestMergeBaseRefusesARevisionGitCannotFind(t *testing.T) {
	dir, _ := mergedBranch(t)
	if _, err := MergeBase(dir, strings.Repeat("0", 40), "trunk"); err == nil {
		t.Error("MergeBase accepted a revision that Git cannot find")
	}
}
