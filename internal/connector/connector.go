// Package connector finds the executable of an agent's ACP connector.
package connector

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/alcubie/delegator/internal/datadir"
)

// Dir returns the connectors directory of the user. Every data directory
// shares it, so it doesn't depend on --data-dir.
func Dir() (string, error) {
	return dirFor(runtime.GOOS)
}

func dirFor(goos string) (string, error) {
	dir, err := datadir.For(goos)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "connectors"), nil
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

// ManifestName is the file in the connectors directory that records what dg
// installed.
const ManifestName = "installed.json"

// Installed is the manifest entry of one connector package.
type Installed struct {
	Version string `json:"version"`
	Date    string `json:"date"`
}

// PackageDir is where npm with --prefix dir puts the files of a package.
func PackageDir(dir, pkg, goos string) string {
	if goos == "windows" {
		return filepath.Join(dir, "node_modules", filepath.FromSlash(pkg))
	}
	return filepath.Join(dir, "lib", "node_modules", filepath.FromSlash(pkg))
}

// Record writes the installed version of pkg into the manifest of dir, keyed
// by package name.
func Record(dir, pkg string, now time.Time) error {
	raw, err := os.ReadFile(filepath.Join(PackageDir(dir, pkg, runtime.GOOS), "package.json"))
	if err != nil {
		return fmt.Errorf("read the installed version of %s: %w", pkg, err)
	}
	var meta struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil || meta.Version == "" {
		return fmt.Errorf("the package.json of %s has no version", pkg)
	}
	manifest := map[string]Installed{}
	path := filepath.Join(dir, ManifestName)
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &manifest); err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	manifest[pkg] = Installed{Version: meta.Version, Date: now.UTC().Format(time.RFC3339)}
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(out, '\n'), 0o644)
}
