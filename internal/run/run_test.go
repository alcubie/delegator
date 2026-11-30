package run

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/alcubie/delegator/internal/store"
	"github.com/alcubie/delegator/internal/testfix"
)

func TestBranchSuffix(t *testing.T) {
	tests := []struct {
		title string
		want  string
	}{
		{"UPPERCASE", "uppercase"},
		{"MixedCase", "mixedcase"},
		{"12numbered", "12numbered"},
		{"Very Very Long Title With Many Words and Characters in this Sentence", "very-very-long-title-with-many-words-and"},
		{"Supercalifragilisticexpialidocious antidisestablishmentarianism xyz", "supercalifragilisticexpialidocious"},
		{"antidisestablishmentarianismfloccinaucinihilipilification", "antidisestablishmentarianismfloccinaucin"},
		{"Handle café orders for Straße", "handle-cafe-orders-for-strasse"},
		{"Здравствуйте мир", "zdravstvuite-mir"},
	}

	for _, test := range tests {
		got := branch(1, test.title)
		want := fmt.Sprintf("delegator/1-%s", test.want)
		if got != want {
			t.Errorf("got = %s, want = %s", got, want)
		}
	}
}

func TestBranchNoAsciiTitle(t *testing.T) {
	got := branch(1, "🎉🎉🎉")
	want := "delegator/1"
	if got != want {
		t.Errorf("got = %s, want = %s", got, want)
	}
}

func TestLatestLogNamesTheNewestLogOfATicket(t *testing.T) {
	dataDir := t.TempDir()
	dir := LogDirPath(dataDir, 17)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Restarts write a log each, and the names order by start time.
	for _, name := range []string{"2026-10-27T16-53-44.689.log", "2026-10-27T09-01-02.000.log", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want := filepath.Join(dir, "2026-10-27T16-53-44.689.log")
	if got, ok := LatestLog(dataDir, 17); !ok || got != want {
		t.Errorf("LatestLog = %q, %v; want %q, true", got, ok, want)
	}
}

func TestLatestLogReportsATicketWithNoLog(t *testing.T) {
	dataDir := t.TempDir()
	if got, ok := LatestLog(dataDir, 17); ok {
		t.Errorf("LatestLog = %q, true; want no log", got)
	}
	if err := os.MkdirAll(LogDirPath(dataDir, 17), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, ok := LatestLog(dataDir, 17); ok {
		t.Errorf("LatestLog of an empty directory = %q, true; want no log", got)
	}
}

func TestProjectCachePathUsesTheDataDirectoryAndProjectID(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "selected data")
	want := filepath.Join(dataDir, "cache", "projects", "17")
	if got := ProjectCachePath(dataDir, 17); got != want {
		t.Errorf("ProjectCachePath = %q, want %q", got, want)
	}
}

func TestProjectCacheCreatesAPrivateDirectory(t *testing.T) {
	path, err := ProjectCache(t.TempDir(), 17)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Errorf("cache permission = %o, want 700", info.Mode().Perm())
	}
}

func TestProjectCacheIsSharedByTicketsAndIsolatedByProject(t *testing.T) {
	dataDir := t.TempDir()
	s := testfix.OpenStore(t, dataDir)
	firstProject, err := s.ProjectID(filepath.Join(t.TempDir(), "first"), "main")
	if err != nil {
		t.Fatal(err)
	}
	secondProject, err := s.ProjectID(filepath.Join(t.TempDir(), "second"), "main")
	if err != nil {
		t.Fatal(err)
	}
	firstTicket, err := s.AddTicket(firstProject, "the first")
	if err != nil {
		t.Fatal(err)
	}
	secondTicket, err := s.AddTicket(firstProject, "the second")
	if err != nil {
		t.Fatal(err)
	}
	otherTicket, err := s.AddTicket(secondProject, "the other")
	if err != nil {
		t.Fatal(err)
	}

	first := ProjectCachePath(dataDir, testfix.ReadTicket(t, dataDir, firstTicket).Project.ID)
	second := ProjectCachePath(dataDir, testfix.ReadTicket(t, dataDir, secondTicket).Project.ID)
	other := ProjectCachePath(dataDir, testfix.ReadTicket(t, dataDir, otherTicket).Project.ID)
	if first != second {
		t.Errorf("tickets of one project got %q and %q", first, second)
	}
	if first == other {
		t.Errorf("different projects both got %q", first)
	}
}

func TestProjectCacheSurvivesWorktreeRemoval(t *testing.T) {
	dataDir := t.TempDir()
	ticket := store.Ticket{
		ID:      7,
		Project: store.Project{ID: 17, Path: testfix.Repo(t, "main"), DefaultBranch: "main"},
		Title:   "Add the thing",
		Branch:  "delegator/7-add-the-thing",
	}
	worktree, _, err := Worktree(dataDir, ticket)
	if err != nil {
		t.Fatal(err)
	}
	cacheDir, err := ProjectCache(dataDir, ticket.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(cacheDir, "reusable artifact")
	if err := os.WriteFile(marker, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveWorktree(dataDir, ticket, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(worktree); !os.IsNotExist(err) {
		t.Errorf("removed worktree stat = %v, want not exist", err)
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != "kept" {
		t.Errorf("cache marker after worktree removal = %q, %v", got, err)
	}
}

// Move HEAD off main to prove the worktree uses the default branch.
func TestWorktreeMakesTheWorktreeOnItsBranch(t *testing.T) {
	repo := testfix.Repo(t, "main")
	testfix.GitIn(t, repo, "checkout", "-q", "-b", "other")
	testfix.CommitIn(t, repo, "second")
	dataDir := t.TempDir()

	path, _, err := Worktree(dataDir, store.Ticket{
		ID:      7,
		Project: store.Project{Path: repo, DefaultBranch: "main"},
		Title:   "Add the thing",
		Branch:  "delegator/7-add-the-thing",
	})
	if err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(dataDir, "worktrees", "7"); path != want {
		t.Errorf("path = %s, want %s", path, want)
	}
	if got := testfix.GitOut(t, path, "rev-parse", "--abbrev-ref", "HEAD"); got != "delegator/7-add-the-thing" {
		t.Errorf("branch = %s, want delegator/7-add-the-thing", got)
	}
	if got, want := testfix.GitOut(t, path, "rev-parse", "HEAD"),
		testfix.GitOut(t, repo, "rev-parse", "main"); got != want {
		t.Errorf("the worktree starts at %s, want main at %s", got, want)
	}
}

// Repeated creation must reuse the existing worktree.
func TestWorktreeThatIsThereAlready(t *testing.T) {
	repo := testfix.Repo(t, "main")
	dataDir := t.TempDir()

	first, _, err := Worktree(dataDir, store.Ticket{
		ID:      7,
		Project: store.Project{Path: repo, DefaultBranch: "main"},
		Title:   "Add the thing",
		Branch:  "delegator/7-add-the-thing",
	})
	if err != nil {
		t.Fatal(err)
	}

	second, _, err := Worktree(dataDir, store.Ticket{
		ID:      7,
		Project: store.Project{Path: repo, DefaultBranch: "main"},
		Title:   "Add the thing",
		Branch:  "delegator/7-add-the-thing",
	})
	if err != nil {
		t.Fatal(err)
	}
	if second != first {
		t.Errorf("second = %s, want %s", second, first)
	}
}

func TestWorktreeAddsASuffixToABranchThatIsTaken(t *testing.T) {
	repo := testfix.Repo(t, "main")
	testfix.GitIn(t, repo, "branch", "delegator/1-test")
	testfix.GitIn(t, repo, "branch", "delegator/1-test-2")
	ticket := store.Ticket{
		ID:      1,
		Project: store.Project{Path: repo, DefaultBranch: "main"},
		Title:   "test",
		Branch:  "delegator/1-test",
	}

	path, name, err := Worktree(t.TempDir(), ticket)
	if err != nil {
		t.Fatal(err)
	}

	if name != "delegator/1-test-3" {
		t.Errorf("branch = %q, want delegator/1-test-3", name)
	}
	if got := testfix.GitOut(t, path, "rev-parse", "--abbrev-ref", "HEAD"); got != name {
		t.Errorf("the worktree is on %q, want %q", got, name)
	}
}

func TestWorktreeKeepsTheNameOfABranchThatIsFree(t *testing.T) {
	ticket := store.Ticket{
		ID:      1,
		Project: store.Project{Path: testfix.Repo(t, "main"), DefaultBranch: "main"},
		Branch:  "delegator/1-test",
	}

	_, name, err := Worktree(t.TempDir(), ticket)
	if err != nil {
		t.Fatal(err)
	}

	if name != "delegator/1-test" {
		t.Errorf("branch = %q, want delegator/1-test", name)
	}
}

func TestWorktreeNamesTheBranchAndProjectWhenEverySuffixIsTaken(t *testing.T) {
	repo := testfix.Repo(t, "main")
	testfix.GitIn(t, repo, "branch", "delegator/1-test")
	for n := 2; n <= maxBranchSuffix; n++ {
		testfix.GitIn(t, repo, "branch", fmt.Sprintf("delegator/1-test-%d", n))
	}
	ticket := store.Ticket{
		ID:      1,
		Project: store.Project{Path: repo, DefaultBranch: "main"},
		Branch:  "delegator/1-test",
	}

	_, _, err := Worktree(t.TempDir(), ticket)

	if err == nil {
		t.Fatal("Worktree succeeded with every branch taken")
	}
	for _, want := range []string{"delegator/1-test", repo} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q doesn't name %q", err, want)
		}
	}
}
