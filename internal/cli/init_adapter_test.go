package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/alcubie/delegator/internal/connector"
	"github.com/alcubie/delegator/internal/store"
	"github.com/alcubie/delegator/internal/testfix"
)

// The test binary doubles as a fake npm: it logs its command line and writes
// the files that npm install --prefix DIR -g PACKAGE would write.
func init() {
	log := os.Getenv("DG_TEST_FAKE_NPM_LOG")
	if log == "" {
		return
	}
	args := os.Args[1:]
	f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(1)
	}
	fmt.Fprintln(f, strings.Join(args, " "))
	f.Close()
	if len(args) != 5 || args[1] != "--prefix" {
		os.Exit(2)
	}
	prefix, pkg := args[2], args[4]
	pkgDir := connector.PackageDir(prefix, pkg, runtime.GOOS)
	bin := filepath.Dir(connector.ExecutablePath(prefix, "x", runtime.GOOS))
	for _, dir := range []string{pkgDir, bin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			os.Exit(1)
		}
	}
	meta := fmt.Sprintf(`{"name": %q, "version": %q}`, pkg, os.Getenv("DG_TEST_FAKE_NPM_VERSION"))
	exe := connector.ExecutablePath(prefix, os.Getenv("DG_TEST_FAKE_NPM_EXECUTABLE"), runtime.GOOS)
	if os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(meta), 0o644) != nil ||
		os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o700) != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func installFakeNPM(t *testing.T, bin string) string {
	t.Helper()
	testBinary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fake, err := os.ReadFile(testBinary)
	if err != nil {
		t.Fatal(err)
	}
	name := "npm"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(bin, name), fake, 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "npm.log")
	t.Setenv("DG_TEST_FAKE_NPM_LOG", log)
	t.Setenv("DG_TEST_FAKE_NPM_VERSION", "1.2.3")
	t.Setenv("DG_TEST_FAKE_NPM_EXECUTABLE", "codex-acp")
	return log
}

func runCodexInit(t *testing.T, dataDir, input string) (string, error) {
	t.Helper()
	s, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.SetIn(strings.NewReader(input))
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	err = runInit(cmd, s, &cfg, initOptions{}, readAgentSelection, runAdapterInstaller)
	return out.String(), err
}

func TestInitInstallsTheConnectorIntoTheSharedDirectory(t *testing.T) {
	dataDir := t.TempDir()
	share := t.TempDir()
	t.Setenv("XDG_DATA_HOME", share)
	bin := t.TempDir()
	executable(t, bin, "codex")
	log := installFakeNPM(t, bin)
	t.Setenv("PATH", bin)
	connectors := filepath.Join(share, "delegator", "connectors")

	out, err := runCodexInit(t, dataDir, "1\ny\nn\n")
	if err != nil {
		t.Fatal(err)
	}
	logged, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := "install --prefix " + connectors + " -g @agentclientprotocol/codex-acp\n"
	if string(logged) != want {
		t.Errorf("npm ran %q, want %q", logged, want)
	}
	if !strings.Contains(out, connectors) || !strings.Contains(out, "Setup complete") {
		t.Errorf("output doesn't name %s and finish setup:\n%s", connectors, out)
	}
	raw, err := os.ReadFile(filepath.Join(connectors, connector.ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]connector.Installed
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	got := manifest["@agentclientprotocol/codex-acp"]
	if got.Version != "1.2.3" || got.Date == "" {
		t.Errorf("manifest = %s, want version 1.2.3 and a date", raw)
	}
	saved, err := testfix.OpenStore(t, dataDir).Agent("codex")
	if err != nil {
		t.Fatal(err)
	}
	found, err := agentExecutable(saved)
	if wantPath := connector.ExecutablePath(connectors, "codex-acp", runtime.GOOS); err != nil || found != wantPath {
		t.Errorf("saved agent resolves to %q, %v; want %q", found, err, wantPath)
	}
}

func TestInitDoesNotInstallAConnectorFoundOnThePATH(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	bin := t.TempDir()
	executable(t, bin, "codex")
	executable(t, bin, "codex-acp")
	log := installFakeNPM(t, bin)
	t.Setenv("PATH", bin)

	out, err := runCodexInit(t, dataDir, "1\nn\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(log); err == nil {
		t.Errorf("npm ran although codex-acp is on the PATH:\n%s", out)
	}
	if !strings.Contains(out, "Setup complete") {
		t.Errorf("setup didn't finish:\n%s", out)
	}
}

func TestInstallerNamesThePackageWhenNPMIsMissing(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	err := runAdapterInstaller(cmd, adapterSpecs["codex"])
	if err == nil || !strings.Contains(err.Error(), "npm is needed") ||
		!strings.Contains(err.Error(), "@agentclientprotocol/codex-acp") {
		t.Fatalf("error = %v, want npm needed for the package", err)
	}
}
