package connector

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func install(t *testing.T, dir, name string) string {
	t.Helper()
	path := ExecutablePath(dir, name, runtime.GOOS)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func environment(t *testing.T) (shared, pathDir string) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	shared, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	pathDir = t.TempDir()
	t.Setenv("PATH", pathDir)
	return shared, pathDir
}

func TestFindUsesTheSharedDirectory(t *testing.T) {
	shared, _ := environment(t)
	want := install(t, shared, "tool-acp")
	if got, err := Find("tool-acp"); err != nil || got != want {
		t.Errorf("Find = %q, %v, want %q", got, err, want)
	}
}

func TestFindPrefersTheSharedDirectoryToThePath(t *testing.T) {
	shared, pathDir := environment(t)
	want := install(t, shared, "tool-acp")
	install(t, pathDir, "tool-acp")
	if got, err := Find("tool-acp"); err != nil || got != want {
		t.Errorf("Find = %q, %v, want %q", got, err, want)
	}
}

func TestFindFallsBackToThePath(t *testing.T) {
	_, pathDir := environment(t)
	want := filepath.Join(pathDir, "tool-acp")
	if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := Find("tool-acp"); err != nil || got != want {
		t.Errorf("Find = %q, %v, want %q", got, err, want)
	}
}

func TestFindDoesNotLookElsewhereForAnAbsolutePath(t *testing.T) {
	shared, pathDir := environment(t)
	install(t, shared, "tool-acp")
	install(t, pathDir, "tool-acp")
	if got, err := Find(filepath.Join(t.TempDir(), "tool-acp")); err == nil {
		t.Errorf("Find = %q, want an error", got)
	}
}

func TestDirIsBelowTheDataDirectoryOfEachPlatform(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "/home/u")
	t.Setenv("LOCALAPPDATA", "/local")
	for goos, want := range map[string]string{
		"linux":   "/home/u/.local/share/delegator/connectors",
		"darwin":  "/home/u/.local/share/delegator/connectors",
		"windows": "/local/delegator/connectors",
	} {
		if got, err := dirFor(goos); err != nil || filepath.ToSlash(got) != want {
			t.Errorf("dirFor(%s) = %q, %v, want %q", goos, got, err, want)
		}
	}
}
