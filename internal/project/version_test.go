package project

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestGitVersionOKReadsPlainAndAppleForms(t *testing.T) {
	min := [2]int{2, 38}
	for _, tc := range []struct {
		text, found string
		ok          bool
	}{
		{"git version 2.43.0\n", "2.43.0", true},
		{"git version 2.38.0\n", "2.38.0", true},
		{"git version 3.0.1\n", "3.0.1", true},
		{"git version 2.37.1 (Apple Git-137.1)\n", "2.37.1", false},
		{"git version 2.39.3 (Apple Git-145)\n", "2.39.3", true},
		{"git version 2.34.1\n", "2.34.1", false},
		{"git version 1.9\n", "1.9", false},
		{"git version 2.38\n", "2.38", true},
	} {
		found, ok := GitVersionOK(tc.text, min)
		if found != tc.found || ok != tc.ok {
			t.Errorf("GitVersionOK(%q) = %q, %v; want %q, %v", tc.text, found, ok, tc.found, tc.ok)
		}
	}
}

func TestGitVersionOKAcceptsATextItCannotRead(t *testing.T) {
	for _, text := range []string{"", "something else\n", "git version next\n"} {
		if _, ok := GitVersionOK(text, [2]int{2, 38}); !ok {
			t.Errorf("GitVersionOK(%q) refused a text it cannot read", text)
		}
	}
}

func TestRequireGitRefusesAnOldGitWithTheVersionFound(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "git", "#!/bin/sh\necho 'git version 1.7.1 (Apple Git-1)'\n")
	if err := os.Chmod(dir+"/git", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	err := RequireGit()
	if !errors.Is(err, ErrGitTooOld) {
		t.Fatalf("err = %v, want %v", err, ErrGitTooOld)
	}
	if !strings.Contains(err.Error(), "Git 1.7.1 is too old") || !strings.Contains(err.Error(), MinGitText()) {
		t.Errorf("message = %q, want the version found and the minimum", err)
	}
}
