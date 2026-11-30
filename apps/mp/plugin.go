package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

// Plugins are separate binaries named mp-<name>. `mp <name> args…` runs one
// when <name> is not a built-in command, the way git runs git-<name>. A plugin
// next to the mp binary wins over one on PATH, so a build in ./bin uses its
// own plugins. The plugin gets MP_BIN, the mp that ran it.

var pluginName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// pluginFor returns the plugin binary that should handle args, or "" when the
// args belong to a built-in command (or to cobra's own unknown-command error).
func pluginFor(args []string) string {
	if len(args) == 0 || !pluginName.MatchString(args[0]) {
		return ""
	}
	if cmd, _, err := rootCmd.Find(args); err == nil && cmd != rootCmd {
		return ""
	}
	for _, c := range rootCmd.Commands() {
		if c.Name() == args[0] || c.HasAlias(args[0]) {
			return ""
		}
	}
	if args[0] == "help" {
		return ""
	}
	return findPlugin(args[0])
}

func findPlugin(name string) string {
	bin := "mp-" + name
	if self, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(self), bin)
		if info, err := os.Stat(sibling); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return sibling
		}
	}
	if path, err := exec.LookPath(bin); err == nil {
		return path
	}
	return ""
}

// runPlugin runs the plugin with the terminal attached and returns its exit
// code.
func runPlugin(path string, args []string) int {
	cmd := exec.Command(path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	self, err := os.Executable()
	if err != nil {
		self = "mp"
	}
	cmd.Env = append(os.Environ(), "MP_BIN="+self)
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	return 0
}

// installedPlugins lists the mp-<name> binaries next to mp and on PATH, by
// name, first one found wins.
func installedPlugins() []string {
	seen := map[string]bool{}
	var dirs []string
	if self, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(self))
	}
	dirs = append(dirs, filepath.SplitList(os.Getenv("PATH"))...)
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name, ok := strings.CutPrefix(e.Name(), "mp-")
			if !ok || !pluginName.MatchString(name) || seen[name] {
				continue
			}
			info, err := e.Info()
			if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
				continue
			}
			if c, _, err := rootCmd.Find([]string{name}); err == nil && c != rootCmd {
				continue
			}
			seen[name] = true
		}
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// addPluginHelp appends the installed plugins to the root help.
func addPluginHelp() {
	defaultHelp := rootCmd.HelpFunc()
	rootCmd.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		defaultHelp(cmd, args)
		if cmd != rootCmd {
			return
		}
		names := installedPlugins()
		if len(names) == 0 {
			return
		}
		out := cmd.OutOrStdout()
		_, _ = fmt.Fprintln(out, "\nPlugins (mp-<name> binaries):")
		for _, n := range names {
			_, _ = fmt.Fprintf(out, "  %s\n", n)
		}
	})
}
