package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jewell-lgtm/monkeypuzzle/internal/config"
	piececmd "github.com/jewell-lgtm/monkeypuzzle/internal/core/piece"
)

// validMultiplexerValues lists the multiplexer options mp recognises.
// "none" is the no-op (print-the-path) fallback. Maybe one day we'll support
// wezterm / kitty / others — drop the adapter in internal/adapters, wire it in
// NewMultiplexer, and add the name here.
var validMultiplexerValues = []string{"tmux", "zellij", "cmux", "herdr", "none"}

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Manage user configuration",
	Long: `Get and set user-level monkeypuzzle configuration: multiplexer, opener,
and workflow safety gates. Project-specific choices such as the Git forge
are configured by 'mp init'. Run 'mp config set --help' to see every key.`,
}

var configGetCmd = &cobra.Command{
	Use:   "get <key>",
	Short: "Get a configuration value",
	Args:  cobra.ExactArgs(1),
	RunE:  runConfigGet,
}

var configSetCmd = &cobra.Command{
	Use:   "set <key> <value>",
	Short: "Set a configuration value",
	Long: `Set a configuration value.

Available keys:
  multiplexer            Terminal multiplexer to use (tmux, zellij, cmux, herdr, none)
  done_require_merged    Whether 'mp done' refuses unmerged pieces (true, false; default true)
  merge_require_updated  Whether 'mp merge' refuses when the target is ahead (true, false; default true)
  handover_path          File relative to the worktree (default .DONOTCOMMIT/HANDOVER.md)
  open_command           Command 'mp open' runs, e.g. 'code {path}' (placeholders: {path} {piece} {project} {branch})`,
	Args: cobra.ExactArgs(2),
	RunE: runConfigSet,
}

func init() {
	rootCmd.AddCommand(configCmd)
	configCmd.AddCommand(configGetCmd)
	configCmd.AddCommand(configSetCmd)

	// Complete the key, then that key's values: `mp config set <TAB>` is how
	// you discover what mp can be told without leaving the prompt.
	configGetCmd.ValidArgsFunction = completeConfigKeys
	configSetCmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) == 0 {
			return completeConfigKeys(cmd, args, toComplete)
		}
		if len(args) > 1 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		switch args[0] {
		case "multiplexer":
			return validMultiplexerValues, cobra.ShellCompDirectiveNoFileComp
		case "done_require_merged", "merge_require_updated":
			return []string{"true", "false"}, cobra.ShellCompDirectiveNoFileComp
		case "merge_strategy":
			return validMergeStrategies, cobra.ShellCompDirectiveNoFileComp
		default:
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
	}
}

// configKeys are every key `mp config get/set` understands.
var configKeys = []string{"multiplexer", "done_require_merged", "merge_require_updated", "merge_strategy", "open_command", "handover_path"}

// validMergeStrategies are the user-level merge_strategy values. It is the
// fallback for projects whose own config declares no `merge.strategy`.
var validMergeStrategies = []string{string(piececmd.MergeLocal), string(piececmd.MergeForge)}

func completeConfigKeys(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return configKeys, cobra.ShellCompDirectiveNoFileComp
}

func runConfigGet(cmd *cobra.Command, args []string) error {
	key := args[0]

	cfg, err := config.LoadUserConfig()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	var value string
	switch key {
	case "multiplexer":
		value = cfg.Multiplexer
	case "done_require_merged":
		value = strconv.FormatBool(cfg.DoneRequiresMerged())
	case "merge_require_updated":
		value = strconv.FormatBool(cfg.MergeRequiresUpdated())
	case "merge_strategy":
		value = cfg.MergeStrategy
		if value == "" {
			value = string(piececmd.MergeLocal)
		}
	case "handover_path":
		value = cfg.HandoverLocation()
	case "open_command":
		value = cfg.OpenCommand
	default:
		return fmt.Errorf("unknown config key: %s", key)
	}

	result := map[string]string{
		"key":   key,
		"value": value,
	}
	jsonData, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(jsonData))
	return nil
}

func runConfigSet(cmd *cobra.Command, args []string) error {
	key := args[0]
	value := args[1]

	cfg, err := config.LoadUserConfig()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	switch key {
	case "multiplexer":
		if !isValidMultiplexer(value) {
			return fmt.Errorf("invalid multiplexer value: %s (valid: %s)", value, strings.Join(validMultiplexerValues, ", "))
		}
		cfg.Multiplexer = value
	case "done_require_merged":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid done_require_merged value: %s (valid: true, false)", value)
		}
		cfg.SetDoneRequireMerged(b)
	case "merge_require_updated":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid merge_require_updated value: %s (valid: true, false)", value)
		}
		cfg.SetMergeRequireUpdated(b)
	case "merge_strategy":
		s, err := piececmd.ParseMergeStrategy(value)
		if err != nil {
			return err
		}
		cfg.MergeStrategy = string(s)
	case "handover_path":
		if err := config.ValidateHandoverPath(value); err != nil {
			return err
		}
		cfg.HandoverPath = value
	case "open_command":
		cfg.OpenCommand = value
	default:
		return fmt.Errorf("unknown config key: %s", key)
	}

	if err := config.SaveUserConfig(cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	result := map[string]string{
		"key":   key,
		"value": value,
	}
	jsonData, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(jsonData))
	return nil
}

func isValidMultiplexer(value string) bool {
	for _, v := range validMultiplexerValues {
		if v == value {
			return true
		}
	}
	return false
}
