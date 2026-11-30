//go:build integration

package main_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writePlugin(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, "mp-"+name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// runWithPath runs mp with only pathDir and the system directories on PATH, so
// plugins installed on the machine running the test don't show up.
func runWithPath(e *testEnv, pathDir string, args ...string) (string, error) {
	cmd := exec.Command(e.binPath, args...)
	cmd.Dir = e.tmpDir
	cmd.Env = append(os.Environ(),
		"PATH="+strings.Join([]string{pathDir, "/usr/bin", "/bin"}, string(os.PathListSeparator)),
		"MP_DATA_DIR="+filepath.Join(e.tmpDir, "data"),
		"MP_CONFIG_DIR="+e.configDir)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestPlugin_DispatchesUnknownCommand pins the plugin contract: a plugin is off
// until `mp plugin enable`, then `mp <name>` runs mp-<name> with the remaining
// args and MP_BIN, keeps its exit code, and never shadows a built-in command.
func TestPlugin_DispatchesUnknownCommand(t *testing.T) {
	e := setupTestEnv(t)
	defer e.cleanup()

	pluginDir := t.TempDir()
	writePlugin(t, pluginDir, "hello", `echo "args:$*"; echo "bin:$MP_BIN"; exit 3`)
	writePlugin(t, pluginDir, "list", `echo "plugin list ran"`)
	writePlugin(t, pluginDir, "mcp", `echo "mcp ran"`)

	out, err := runWithPath(e, pluginDir, "hello", "a")
	if err == nil || strings.Contains(out, "args:") || !strings.Contains(out, "mp plugin enable hello") {
		t.Fatalf("an installed plugin should be off until enabled, got err=%v\n%s", err, out)
	}
	out, _ = runWithPath(e, pluginDir, "--help")
	if !strings.Contains(out, "Installed but off: hello") {
		t.Errorf("root help should point at the plugin that is off, got: %s", out)
	}
	if out, err = runWithPath(e, pluginDir, "plugin", "enable", "nosuchplugin"); err == nil {
		t.Errorf("enabling a plugin that is not installed should fail: %s", out)
	}
	if out, err = runWithPath(e, pluginDir, "plugin", "enable", "hello"); err != nil {
		t.Fatalf("mp plugin enable hello: %v\n%s", err, out)
	}
	var listed []struct {
		Name      string `json:"name"`
		Installed bool   `json:"installed"`
		Enabled   bool   `json:"enabled"`
	}
	out, err = runWithPath(e, pluginDir, "plugin", "list", "--json")
	if err != nil || json.Unmarshal([]byte(out), &listed) != nil {
		t.Fatalf("mp plugin list --json: %v\n%s", err, out)
	}
	if len(listed) != 1 || listed[0].Name != "hello" || !listed[0].Installed || !listed[0].Enabled {
		t.Errorf("plugin list should show hello installed and on (and neither list nor the mcp companion), got %+v", listed)
	}

	out, err = runWithPath(e, pluginDir, "hello", "a", "--flag", "b c")
	var exitErr *exec.ExitError
	if err == nil || !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Fatalf("mp hello should exit 3 from the plugin, got err=%v\n%s", err, out)
	}
	if !strings.Contains(out, "args:a --flag b c") {
		t.Errorf("plugin should get the remaining args, got: %s", out)
	}
	if !strings.Contains(out, "bin:"+e.binPath) {
		t.Errorf("plugin should get MP_BIN=%s, got: %s", e.binPath, out)
	}

	out, _ = runWithPath(e, pluginDir, "list", "--json")
	if strings.Contains(out, "plugin list ran") {
		t.Errorf("a plugin must not shadow the built-in list: %s", out)
	}

	out, err = runWithPath(e, pluginDir, "nosuchplugin")
	if err == nil || !strings.Contains(out, "unknown command") {
		t.Errorf("a missing plugin should be cobra's unknown command, got err=%v\n%s", err, out)
	}

	out, err = runWithPath(e, pluginDir, "--help")
	if err != nil {
		t.Fatalf("mp --help: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Plugins") || !strings.Contains(out, "  hello") {
		t.Errorf("root help should list the hello plugin, got: %s", out)
	}
	if _, plugins, _ := strings.Cut(out, "Plugins"); strings.Contains(plugins, "  list") {
		t.Errorf("a plugin named like a built-in should not be listed: %s", out)
	}

	if out, err = runWithPath(e, pluginDir, "plugin", "disable", "hello"); err != nil {
		t.Fatalf("mp plugin disable hello: %v\n%s", err, out)
	}
	if out, err = runWithPath(e, pluginDir, "hello"); err == nil || strings.Contains(out, "args:") {
		t.Errorf("a disabled plugin should not run, got err=%v\n%s", err, out)
	}
}
