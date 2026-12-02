package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

func init() {
	agentCmd.AddCommand(&cobra.Command{
		Use: "pick", Short: "Find a live agent across local projects and focus its pane",
		Args: cobra.NoArgs, RunE: pickAgent,
	})
}

func pickAgent(cmd *cobra.Command, _ []string) error {
	ctx := cmd.Context()
	deps := newAgentDeps()
	items, err := newAgentHandler(deps).ListAll(ctx)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.ErrOrStderr(), "No live Monkeypuzzle agents on this host.")
		return err
	}

	// Keep the selection key separate from the display. Agent names and
	// workspaces may repeat. The index identifies the exact list item.
	var rows bytes.Buffer
	singleLine := strings.NewReplacer("\t", " ", "\n", " ", "\r", " ", "\x1b", "", "\x00", "")
	for i, item := range items {
		dot := "○"
		color := "32"
		switch item.Status {
		case "blocked":
			dot, color = "●", "31"
		case "working":
			dot, color = "●", "33"
		case "done":
			dot, color = "●", "36"
		}
		if os.Getenv("NO_COLOR") == "" {
			dot = "\x1b[" + color + "m" + dot + "\x1b[0m"
		}
		name := item.Name
		if name == "" {
			name = item.Kind
		}
		if name == "" {
			name = item.ID
		}
		fmt.Fprintf(&rows, "%d\t%s\t%s Local · %s\n    %s  ·  %s\x00",
			i, singleLine.Replace(item.Pane), dot, singleLine.Replace(item.SessionName),
			singleLine.Replace(name), singleLine.Replace(item.Status))
	}
	args := []string{"--read0", "--ansi", "--delimiter=\t", "--with-nth=3..", "--layout=reverse",
		"--highlight-line", "--header=agents · priority", "--prompt=agents> "}
	switch configuredMultiplexer(deps.Exec).Name() {
	case "tmux":
		args = append(args, "--preview=tmux capture-pane -pJ -t {2} 2>/dev/null")
	case "herdr":
		args = append(args, "--preview=herdr pane read {2} --source visible --raw 2>/dev/null")
	}
	args = append(args, "--preview-window=right,55%,hidden", "--bind=ctrl-/:toggle-preview")
	picker := exec.CommandContext(ctx, "fzf", args...)
	picker.Stdin, picker.Stderr = &rows, os.Stderr
	selected, err := picker.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && (exit.ExitCode() == 1 || exit.ExitCode() == 130) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("agent picker: %w", err)
	}
	key, _, ok := strings.Cut(string(selected), "\t")
	i, err := strconv.Atoi(key)
	if !ok || err != nil || i < 0 || i >= len(items) {
		return fmt.Errorf("invalid agent picker selection")
	}
	_, err = focusOrSwitchAgent(ctx, items[i])
	return err
}
