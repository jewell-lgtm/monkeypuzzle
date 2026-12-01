package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jewell-lgtm/monkeypuzzle/internal/paths"
)

// Config is ~/.config/monkeypuzzle/plugins/desk/config.json (mp's config
// directory; MP_CONFIG_DIR moves it).
type Config struct {
	// DefaultDesk is the desk used when neither --desk nor MP_DESK names one.
	DefaultDesk string `json:"default_desk,omitempty"`
	// Desks holds per-desk settings, keyed by desk id.
	Desks map[string]DeskConfig `json:"desks,omitempty"`
}

// DeskConfig is one desk's settings.
type DeskConfig struct {
	TopicModel topicModelConfig `json:"topic_model,omitzero"`
	// Launcher starts the agent for `mp desk start`. Each element is one
	// argument (no shell); {worktree} {piece} {piece_id} {project}
	// {handover} {prompt} {desk} are filled in, and a leading ~/ is the home
	// directory. The args after `--` on the command line are appended, and
	// the prompt is also on stdin. Empty means the default: the Agent command
	// started in the piece's session with `mp agent start`.
	Launcher []string `json:"launcher,omitempty"`
	// Agent is the default launcher's agent command; the prompt is appended
	// as its last argument. Defaults to ["claude"].
	Agent []string `json:"agent,omitempty"`
	// Log sends the work log somewhere other than the desk's database.
	Log LogConfig `json:"log,omitempty"`
}

// LogConfig names the commands that keep a desk's work logs, written like
// Launcher and run in the piece's worktree with the same placeholders and
// MP_DESK_* variables.
type LogConfig struct {
	// Add gets each `mp desk log add` line on stdin, and its time (RFC 3339)
	// in MP_DESK_LOG_AT. When set, the line is not stored in the database.
	Add []string `json:"add,omitempty"`
	// Show prints the piece's log for `mp desk log show`.
	Show []string `json:"show,omitempty"`
}

var deskID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

func configPath() (string, error) {
	dir, err := paths.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "plugins", "desk", "config.json"), nil
}

func loadConfig() (Config, error) {
	var c Config
	path, err := configPath()
	if err != nil {
		return c, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// resolveDesk picks the desk: the flag, then MP_DESK, then the configured
// default, then "default".
func resolveDesk(flag string, c Config) (string, error) {
	desk := strings.TrimSpace(flag)
	if desk == "" {
		desk = strings.TrimSpace(os.Getenv("MP_DESK"))
	}
	if desk == "" {
		desk = c.DefaultDesk
	}
	if desk == "" {
		desk = "default"
	}
	if !deskID.MatchString(desk) {
		return "", fmt.Errorf("invalid desk id %q (lowercase letters, digits, - and _)", desk)
	}
	return desk, nil
}

func expandLauncher(template []string, vars map[string]string, extra []string) []string {
	home, _ := os.UserHomeDir()
	pairs := make([]string, 0, 2*len(vars))
	for k, v := range vars {
		pairs = append(pairs, "{"+k+"}", v)
	}
	fill := strings.NewReplacer(pairs...)
	out := make([]string, 0, len(template)+len(extra))
	for _, arg := range template {
		if home != "" && strings.HasPrefix(arg, "~/") {
			arg = filepath.Join(home, arg[2:])
		}
		out = append(out, fill.Replace(arg))
	}
	return append(out, extra...)
}
