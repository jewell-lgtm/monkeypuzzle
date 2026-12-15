// Package config handles user-level configuration for monkeypuzzle.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/jewell-lgtm/monkeypuzzle/internal/paths"
)

const (
	configFileName = "config.json"
)

// UserConfig represents user-level monkeypuzzle configuration.
type UserConfig struct {
	HandoverPath string `json:"handover_path,omitempty"`
	Multiplexer  string `json:"multiplexer,omitempty"` // "tmux", "zellij", "cmux", "herdr", or "none"
	// DoneRequireMerged gates `mp done` on the piece branch being merged.
	// Pointer so an absent key means the default (true) rather than false.
	DoneRequireMerged *bool `json:"done_require_merged,omitempty"`
	// MergeRequireUpdated gates `mp merge` on the target having no commits the
	// piece lacks. Pointer so an absent key means the default (true).
	MergeRequireUpdated *bool `json:"merge_require_updated,omitempty"`
	// OpenCommand is the template `mp open` runs — e.g. "code {path}". Empty
	// means no opener is configured and `mp open` only reports the path.
	OpenCommand string `json:"open_command,omitempty"`
	// MergeStrategy is the fallback for projects that declare none: "local"
	// squashes into the target branch here, "forge" merges the piece's open
	// PR/MR. Empty means "local".
	MergeStrategy string `json:"merge_strategy,omitempty"`
	// Plugins names the mp-<name> plugins that are switched on. A plugin that
	// is installed but not listed here is off.
	Plugins map[string]bool `json:"plugins,omitempty"`
}

// PluginEnabled reports whether the plugin is switched on.
func (c UserConfig) PluginEnabled(name string) bool {
	return c.Plugins[name]
}

// SetPluginEnabled switches a plugin on or off.
func (c *UserConfig) SetPluginEnabled(name string, on bool) {
	if !on {
		delete(c.Plugins, name)
		return
	}
	if c.Plugins == nil {
		c.Plugins = map[string]bool{}
	}
	c.Plugins[name] = true
}

// DoneRequiresMerged reports whether `mp done` refuses unmerged pieces
// (default true; `mp done --force` bypasses it per call).
func (c UserConfig) DoneRequiresMerged() bool {
	return c.DoneRequireMerged == nil || *c.DoneRequireMerged
}

// SetDoneRequireMerged sets the done_require_merged key.
func (c *UserConfig) SetDoneRequireMerged(v bool) {
	c.DoneRequireMerged = &v
}

// MergeRequiresUpdated reports whether `mp merge` refuses a piece whose target
// is ahead (default true; `mp merge --no-update-check` bypasses it per call).
func (c UserConfig) MergeRequiresUpdated() bool {
	return c.MergeRequireUpdated == nil || *c.MergeRequireUpdated
}

// SetMergeRequireUpdated sets the merge_require_updated key.
func (c *UserConfig) SetMergeRequireUpdated(v bool) {
	c.MergeRequireUpdated = &v
}

// DefaultUserConfig returns config with default values.
func DefaultUserConfig() UserConfig {
	return UserConfig{
		Multiplexer: "none",
	}
}

// LoadUserConfig loads user config from ~/.config/monkeypuzzle/config.json.
// Returns default config if file doesn't exist.
func LoadUserConfig() (UserConfig, error) {
	configDir, err := paths.ConfigDir()
	if err != nil {
		return DefaultUserConfig(), nil
	}

	configPath := filepath.Join(configDir, configFileName)
	data, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return DefaultUserConfig(), nil
		}
		return UserConfig{}, err
	}

	var cfg UserConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return UserConfig{}, err
	}

	// Apply defaults for missing fields
	if cfg.Multiplexer == "" {
		cfg.Multiplexer = "none"
	}

	return cfg, nil
}

// UserConfigPath returns the path where the user config would be stored.
// The file may not exist; use UserConfigExists to check.
func UserConfigPath() (string, error) {
	configDir, err := paths.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDir, configFileName), nil
}

// UserConfigExists reports whether the user config file is present on disk.
func UserConfigExists() bool {
	path, err := UserConfigPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// SaveUserConfig writes user config to ~/.config/monkeypuzzle/config.json.
func SaveUserConfig(cfg UserConfig) error {
	configDir, err := paths.ConfigDir()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(configDir, 0755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	configPath := filepath.Join(configDir, configFileName)
	return os.WriteFile(configPath, data, 0644)
}
