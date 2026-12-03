package handler

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func executableDir(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(exe)
}

func pathOf(environ []string) string {
	for _, entry := range environ {
		if len(entry) > 5 && entry[:5] == "PATH=" {
			return entry[5:]
		}
	}
	return ""
}

func TestWithExecutableOnPathPutsTheDirectoryFirst(t *testing.T) {
	sep := string(os.PathListSeparator)
	got := pathOf(WithExecutableOnPath([]string{"A=1", "PATH=/usr/bin" + sep + "/bin"}))
	if want := executableDir(t) + sep + "/usr/bin" + sep + "/bin"; got != want {
		t.Errorf("PATH = %q, want %q", got, want)
	}
}

func TestWithExecutableOnPathLeavesAPathThatStartsWithTheDirectory(t *testing.T) {
	in := []string{"PATH=" + executableDir(t) + string(os.PathListSeparator) + "/bin", "A=1"}
	got := WithExecutableOnPath(slices.Clone(in))
	if pathOf(got) != pathOf(in) || len(got) != len(in) {
		t.Errorf("environment = %v, want PATH unchanged from %v", got, in)
	}
}

func TestWithExecutableOnPathCreatesAPath(t *testing.T) {
	if got := pathOf(WithExecutableOnPath([]string{"A=1"})); got != executableDir(t) {
		t.Errorf("PATH = %q, want %q", got, executableDir(t))
	}
}

func TestStartGivesTheAgentAPathThatFindsThisExecutable(t *testing.T) {
	t.Setenv("PATH", "/usr/bin")
	_, record, _ := start(t, t.TempDir())
	want := executableDir(t) + string(os.PathListSeparator) + "/usr/bin"
	if got := readRecord(t, record).Path; got != want {
		t.Errorf("agent PATH = %q, want %q", got, want)
	}
}
