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

	"github.com/jewell-lgtm/monkeypuzzle/internal/config"
	"github.com/jewell-lgtm/monkeypuzzle/pkg/cli"
)

// Plugins are separate binaries named mp-<name>. `mp <name> args…` runs one
// when <name> is not a built-in command and the plugin is switched on, the way
// git runs git-<name>. A plugin next to the mp binary wins over one on PATH,
// so a build in ./bin uses its own plugins. The plugin gets MP_BIN, the mp
// that ran it. Every plugin is off until `mp plugin enable <name>`.

var pluginName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// companions are binaries that ship beside mp under the mp- prefix but are not
// plugins: mp-mcp is the MCP server an assistant runs, not an mp subcommand.
var companions = map[string]bool{"mcp": true}

// isBuiltin reports whether name is one of mp's own commands or aliases, or a
// companion binary.
func isBuiltin(name string) bool {
	if name == "help" || companions[name] {
		return true
	}
	if cmd, _, err := rootCmd.Find([]string{name}); err == nil && cmd != rootCmd {
		return true
	}
	for _, c := range rootCmd.Commands() {
		if c.Name() == name || c.HasAlias(name) {
			return true
		}
	}
	return false
}

// pluginFor returns the plugin binary that should handle args, or "" when the
// args belong to a built-in command (or to cobra's own unknown-command error).
func pluginFor(args []string) string {
	if len(args) == 0 || !pluginName.MatchString(args[0]) || isBuiltin(args[0]) {
		return ""
	}
	return findPlugin(args[0])
}

func findPlugin(name string) string {
	bin := "mp-" + name
	if self, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(self), bin)
		if isExecutableFile(sibling) {
			return sibling
		}
	}
	if path, err := exec.LookPath(bin); err == nil {
		return path
	}
	return ""
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

// pluginGate returns an error when the plugin is installed but switched off.
func pluginGate(name string) error {
	cfg, err := config.LoadUserConfig()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if !cfg.PluginEnabled(name) {
		return fmt.Errorf("the %s plugin is installed but off; turn it on with: mp plugin enable %s", name, name)
	}
	return nil
}

// The bundled desk plugin also provides the top-level topics command.
func registerDeskTopics() {
	path := findPlugin("desk")
	if path == "" || pluginGate("desk") != nil {
		return
	}
	topics := &cobra.Command{
		Use: "topics", Short: "Browse and manage topics on your desk",
		GroupID: "navigate", DisableFlagParsing: true,
		Run: func(_ *cobra.Command, args []string) {
			os.Exit(runPlugin(path, append([]string{"topics"}, args...)))
		},
	}
	topics.SetHelpFunc(func(_ *cobra.Command, _ []string) {
		os.Exit(runPlugin(path, []string{"topics", "--help"}))
	})
	rootCmd.AddCommand(topics)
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

type pluginInfo struct {
	Name      string `json:"name"`
	Path      string `json:"path,omitempty"`
	Installed bool   `json:"installed"`
	Enabled   bool   `json:"enabled"`
}

// installedPlugins lists the mp-<name> binaries next to mp and on PATH, by
// name, first one found wins.
func installedPlugins() map[string]string {
	found := map[string]string{}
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
			if !ok || !pluginName.MatchString(name) || found[name] != "" || isBuiltin(name) {
				continue
			}
			path := filepath.Join(dir, e.Name())
			if isExecutableFile(path) {
				found[name] = path
			}
		}
	}
	return found
}

// pluginStates lists every installed plugin, plus any switched on that is not
// installed, sorted by name.
func pluginStates() ([]pluginInfo, error) {
	cfg, err := config.LoadUserConfig()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	installed := installedPlugins()
	var out []pluginInfo
	for name, path := range installed {
		out = append(out, pluginInfo{Name: name, Path: path, Installed: true, Enabled: cfg.PluginEnabled(name)})
	}
	for name, on := range cfg.Plugins {
		if _, ok := installed[name]; on && !ok {
			out = append(out, pluginInfo{Name: name, Enabled: true})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// addPluginHelp appends the plugins to the root help: the ones switched on,
// and a pointer to the ones that are installed but off.
func addPluginHelp() {
	defaultHelp := rootCmd.HelpFunc()
	rootCmd.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		defaultHelp(cmd, args)
		if cmd != rootCmd {
			return
		}
		states, err := pluginStates()
		if err != nil {
			return
		}
		var on, off []string
		for _, p := range states {
			switch {
			case p.Installed && p.Enabled:
				on = append(on, p.Name)
			case p.Installed:
				off = append(off, p.Name)
			}
		}
		out := cmd.OutOrStdout()
		if len(on) > 0 {
			_, _ = fmt.Fprintln(out, "\nPlugins (mp-<name> binaries):")
			for _, n := range on {
				_, _ = fmt.Fprintf(out, "  %s\n", n)
			}
		}
		if len(off) > 0 {
			_, _ = fmt.Fprintf(out, "\nInstalled but off: %s (mp plugin enable <name>)\n", strings.Join(off, ", "))
		}
	})
}

var flagPluginListJSON bool

var pluginCmd = &cobra.Command{
	Use:     "plugin",
	Aliases: []string{"plugins"},
	Short:   "List plugins and switch them on or off",
	Long: `Plugins are mp-<name> binaries that run as 'mp <name>'. mp finds them next
to its own binary or on PATH. Every plugin is off until you switch it on, and
the choice is kept in mp's user config.`,
}

var pluginListCmd = &cobra.Command{
	Use:   "list",
	Short: "List installed plugins and whether each is on",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		states, err := pluginStates()
		if err != nil {
			return err
		}
		if flagPluginListJSON || !cli.IsStdoutTerminal() {
			if states == nil {
				states = []pluginInfo{}
			}
			return cli.PrintJSON(states)
		}
		if len(states) == 0 {
			fmt.Println("No plugins installed.")
			return nil
		}
		for _, p := range states {
			state := "off"
			if p.Enabled {
				state = "on"
			}
			where := p.Path
			if !p.Installed {
				where = "not installed"
			}
			fmt.Printf("%-12s %-4s %s\n", p.Name, state, where)
		}
		return nil
	},
}

var pluginEnableCmd = &cobra.Command{
	Use:   "enable <name>",
	Short: "Switch a plugin on",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]
		if !pluginName.MatchString(name) || isBuiltin(name) {
			return fmt.Errorf("%q is not a plugin name", name)
		}
		if findPlugin(name) == "" {
			return fmt.Errorf("no mp-%s binary next to mp or on PATH", name)
		}
		return setPlugin(name, true)
	},
}

var pluginDisableCmd = &cobra.Command{
	Use:   "disable <name>",
	Short: "Switch a plugin off",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return setPlugin(args[0], false)
	},
}

func setPlugin(name string, on bool) error {
	cfg, err := config.LoadUserConfig()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	cfg.SetPluginEnabled(name, on)
	if err := config.SaveUserConfig(cfg); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	path := findPlugin(name)
	return cli.PrintJSON(pluginInfo{Name: name, Path: path, Installed: path != "", Enabled: on})
}

func init() {
	pluginListCmd.Flags().BoolVar(&flagPluginListJSON, "json", false, "Output JSON")
	pluginCmd.AddCommand(pluginListCmd, pluginEnableCmd, pluginDisableCmd)
	rootCmd.AddCommand(pluginCmd)
}
