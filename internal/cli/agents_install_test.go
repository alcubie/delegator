package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/alcubie/delegator/internal/connector"
)

func TestAgentsInstallRunsNPMAndRecordsTheConnector(t *testing.T) {
	share := t.TempDir()
	t.Setenv("XDG_DATA_HOME", share)
	bin := t.TempDir()
	log := installFakeNPM(t, bin)
	t.Setenv("PATH", bin)
	connectors := filepath.Join(share, "delegator", "connectors")

	if _, err := runIn(t, t.TempDir(), t.TempDir(), "agents", "install", "codex"); err != nil {
		t.Fatal(err)
	}
	logged, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if want := "install --prefix " + connectors + " -g @agentclientprotocol/codex-acp\n"; string(logged) != want {
		t.Errorf("npm ran %q, want %q", logged, want)
	}
	raw, err := os.ReadFile(filepath.Join(connectors, connector.ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]connector.Installed
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if got := manifest["@agentclientprotocol/codex-acp"]; got.Version != "1.2.3" {
		t.Errorf("manifest = %s, want version 1.2.3", raw)
	}
}

func TestAgentsInstallDryRunPrintsTheCommandWithoutRunningIt(t *testing.T) {
	share := t.TempDir()
	t.Setenv("XDG_DATA_HOME", share)
	bin := t.TempDir()
	log := installFakeNPM(t, bin)
	t.Setenv("PATH", bin)

	out, err := runIn(t, t.TempDir(), t.TempDir(), "agents", "install", "claude", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	connectors := filepath.Join(share, "delegator", "connectors")
	if want := "npm install --prefix " + connectors + " -g @agentclientprotocol/claude-agent-acp\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if _, err := os.Stat(log); err == nil {
		t.Error("npm ran during --dry-run")
	}
	if _, err := os.Stat(connectors); err == nil {
		t.Error("--dry-run created the connectors directory")
	}
}

func TestAgentsInstallRefusesAnAgentWithoutAConnector(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	_, err := runIn(t, t.TempDir(), t.TempDir(), "agents", "install", "local")
	if err == nil || !strings.Contains(err.Error(), `"local" has no connector`) ||
		!strings.Contains(err.Error(), "claude, codex") {
		t.Fatalf("error = %v, want the agent without a connector and the agents with one", err)
	}
}

func TestAgentsInstallNamesThePackageWhenNPMIsMissing(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	_, err := runIn(t, t.TempDir(), t.TempDir(), "agents", "install", "codex")
	if err == nil || !strings.Contains(err.Error(), "npm is needed") {
		t.Fatalf("error = %v, want npm needed", err)
	}
}

func TestAgentsInstallReportsTheExitStatusOfNPM(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake npm is a shell script")
	}
	share := t.TempDir()
	t.Setenv("XDG_DATA_HOME", share)
	bin := t.TempDir()
	script := "#!/bin/sh\necho npm broke >&2\nexit 3\n"
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	_, errOut, err := runInOutputs(t, t.TempDir(), t.TempDir(), "", "agents", "install", "codex")
	if err == nil || !strings.Contains(err.Error(), "npm exited with status 3") {
		t.Fatalf("error = %v, want the exit status of npm", err)
	}
	if !strings.Contains(errOut, "npm broke") {
		t.Errorf("stderr = %q, want the output of npm", errOut)
	}
	if _, err := os.Stat(filepath.Join(share, "delegator", "connectors", connector.ManifestName)); err == nil {
		t.Error("a failed install was recorded")
	}
}
