package handler

import (
	"os"
	"path/filepath"
	"strings"
)

// WithExecutableOnPath returns environ with the directory of the running
// executable first on PATH, so that an agent can call the same dg. A PATH that
// already starts with that directory stays as it is.
func WithExecutableOnPath(environ []string) []string {
	exe, err := os.Executable()
	if err != nil {
		return environ
	}
	dir := filepath.Dir(exe)
	const prefix = "PATH="
	result := make([]string, 0, len(environ)+1)
	path := ""
	for _, entry := range environ {
		if value, ok := strings.CutPrefix(entry, prefix); ok {
			path = value
			continue
		}
		result = append(result, entry)
	}
	if path == "" {
		path = dir
	} else if first, _, _ := strings.Cut(path, string(os.PathListSeparator)); first != dir {
		path = dir + string(os.PathListSeparator) + path
	}
	return append(result, prefix+path)
}
