// Package connector finds the executable of an agent's ACP connector.
package connector

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Dir returns the connectors directory of the user. Every data directory
// shares it, so it doesn't depend on --data-dir.
func Dir() (string, error) {
	return dirFor(runtime.GOOS)
}

func dirFor(goos string) (string, error) {
	switch goos {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Application Support", "Delegator", "connectors"), nil
	case "windows":
		dir := os.Getenv("LOCALAPPDATA")
		if dir == "" {
			return "", errors.New("%LOCALAPPDATA% is not set")
		}
		return filepath.Join(dir, "Delegator", "connectors"), nil
	}
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		return filepath.Join(dir, "delegator", "connectors"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "delegator", "connectors"), nil
}

// ExecutablePath is where npm with --prefix dir puts the executable name.
func ExecutablePath(dir, name, goos string) string {
	if goos == "windows" {
		return filepath.Join(dir, name+".cmd")
	}
	return filepath.Join(dir, "bin", name)
}

// Find resolves command to an executable. A command with a directory part is
// used as it is. A bare name is looked for in the connectors directory, then
// on the PATH.
func Find(command string) (string, error) {
	if filepath.Base(command) != command {
		return exec.LookPath(command)
	}
	if dir, err := Dir(); err == nil {
		if path, err := exec.LookPath(ExecutablePath(dir, command, runtime.GOOS)); err == nil {
			return path, nil
		}
	}
	return exec.LookPath(command)
}
