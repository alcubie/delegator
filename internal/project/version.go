package project

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
)

// MinGitVersion is the oldest Git that Delegator runs on, as major and minor.
// `git merge-tree --write-tree` needs it.
var MinGitVersion = [2]int{2, 38}

// ErrGitTooOld shows that the Git on the PATH is older than MinGitVersion.
var ErrGitTooOld = errors.New("git is too old")

var gitVersionText = regexp.MustCompile(`^git version (\d+)\.(\d+)(?:\.(\d+))?`)

// GitTooOldError carries the version that RequireGit found.
type GitTooOldError struct {
	Found string
}

// MinGitText gives MinGitVersion as text, for example in a message or a doc.
func MinGitText() string {
	return fmt.Sprintf("%d.%d", MinGitVersion[0], MinGitVersion[1])
}

func (e *GitTooOldError) Error() string {
	return fmt.Sprintf("Git %s is too old. Delegator needs Git %s or later.", e.Found, MinGitText())
}

func (e *GitTooOldError) Is(target error) bool { return target == ErrGitTooOld }

// GitVersionOK reports whether the output of `git --version` names a version
// that is at least min. A text that does not read as a version counts as new
// enough, so an unusual build of Git is not refused. The version is returned
// as written, without the build suffix.
func GitVersionOK(text string, min [2]int) (found string, ok bool) {
	m := gitVersionText.FindStringSubmatch(text)
	if m == nil {
		return "", true
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	found = m[1] + "." + m[2]
	if m[3] != "" {
		found += "." + m[3]
	}
	return found, major > min[0] || (major == min[0] && minor >= min[1])
}

// RequireGit returns a *GitTooOldError when the Git on the PATH is older than
// MinGitVersion, and ErrGitNotOnPath when there is no Git.
func RequireGit() error {
	out, err := exec.Command("git", "--version").Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return ErrGitNotOnPath
		}
		return nil
	}
	if found, ok := GitVersionOK(string(out), MinGitVersion); !ok {
		return &GitTooOldError{Found: found}
	}
	return nil
}
