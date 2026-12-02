package datadir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Inject the platform to verify Windows LOCALAPPDATA behavior on any host.
func TestDataDirOnWindowsTakesLocalAppData(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", `C:\Users\person\AppData\Local`)

	got, err := For("windows")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(`C:\Users\person\AppData\Local`, "delegator"); got != want {
		t.Errorf("For(windows) = %q, want %q", got, want)
	}
}

// Missing LOCALAPPDATA must fail rather than create a relative data path.
func TestDataDirOnWindowsWithNoLocalAppData(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", "")

	got, err := For("windows")
	if err == nil {
		t.Fatalf("For(windows) with no LOCALAPPDATA = %q, want an error", got)
	}
	if !strings.Contains(err.Error(), "LOCALAPPDATA") {
		t.Errorf("the error is %q, which does not name LOCALAPPDATA", err)
	}
}

// XDG_DATA_HOME must override LOCALAPPDATA even on Windows.
func TestXDGDataHomeWinsOnEachSystem(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "/somewhere/data")
	t.Setenv("LOCALAPPDATA", `C:\Users\person\AppData\Local`)

	for _, goos := range []string{"linux", "darwin", "windows"} {
		got, err := For(goos)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join("/somewhere/data", "delegator"); got != want {
			t.Errorf("For(%s) = %q, want %q", goos, got, want)
		}
	}
}

// Unix defaults must ignore LOCALAPPDATA even when it is set.
func TestDataDirOffWindowsIsTheXDGDirectory(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", `C:\Users\person\AppData\Local`)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	for _, goos := range []string{"linux", "darwin"} {
		got, err := For(goos)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(home, ".local", "share", "delegator"); got != want {
			t.Errorf("For(%s) = %q, want %q", goos, got, want)
		}
	}
}
