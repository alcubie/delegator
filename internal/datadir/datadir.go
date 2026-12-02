// Package datadir finds the data directory of Delegator for a platform.
package datadir

import (
	"errors"
	"os"
	"path/filepath"
)

// For accepts a platform name for tests. XDG_DATA_HOME overrides all
// platforms; otherwise Windows uses LOCALAPPDATA and other systems use the
// XDG default.
func For(goos string) (string, error) {
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		return filepath.Join(dir, "delegator"), nil
	}
	if goos == "windows" {
		dir := os.Getenv("LOCALAPPDATA")
		if dir == "" {
			return "", errors.New("%LOCALAPPDATA% is not set")
		}
		return filepath.Join(dir, "delegator"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "delegator"), nil
}
