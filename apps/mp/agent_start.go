package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jewell-lgtm/monkeypuzzle/internal/adapters"
	"github.com/jewell-lgtm/monkeypuzzle/internal/core"
	"github.com/jewell-lgtm/monkeypuzzle/internal/projectdir"
	"github.com/jewell-lgtm/monkeypuzzle/pkg/cli"
)

var agentStartCmd = &cobra.Command{
	Use:   "start [--piece <name>] -- <command>...",
	Short: "Start a command in a piece's session without switching to it",
	Long: `Create the piece's multiplexer session if it is missing, without moving
your client, and type the command into it — the way a script or another agent
starts an agent in a piece while you stay where you are.

The piece is the current directory's, or --piece. A single argument after --
is typed as written (so it can carry its own quoting); several are
shell-quoted and joined. Requires tmux or herdr, and mp must run inside it.`,
	Args: cobra.MinimumNArgs(1),
	RunE: runAgentStart,
}

var (
	flagAgentStartPiece string
	flagAgentStartJSON  bool
)

func init() {
	agentStartCmd.Flags().StringVar(&flagAgentStartPiece, "piece", "", "Piece to start in (default: the piece you're in)")
	agentStartCmd.Flags().BoolVar(&flagAgentStartJSON, "json", false, "Output JSON even on a terminal")
	_ = agentStartCmd.RegisterFlagCompletionFunc("piece", completePieceNames)
	agentCmd.AddCommand(agentStartCmd)
}

func runAgentStart(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	if dash := cmd.ArgsLenAtDash(); dash > 0 {
		return fmt.Errorf("put the command after --: mp agent start [--piece <name>] -- <command>")
	}
	fs := adapters.NewOSFS("")
	loc, err := locatePiece(ctx, fs, strings.TrimSpace(flagAgentStartPiece))
	if err != nil {
		return err
	}
	if loc.placed() {
		return fmt.Errorf("%q is placed on %s: start the agent on that box", loc.name, loc.placement.Box)
	}
	root, err := projectdir.MainRepoRoot(loc.workDir)
	if err != nil {
		return err
	}

	deps := newAgentDeps()
	pieces, err := newPieceHandler(deps).ListPieces(ctx, root)
	if err != nil {
		return err
	}
	want := canonicalPath(loc.workDir)
	var name, sessionName string
	for _, p := range pieces {
		if canonicalPath(p.WorktreePath) == want {
			name, sessionName = p.Name, p.SessionName
			break
		}
	}
	if sessionName == "" {
		return fmt.Errorf("%s is not a piece worktree", loc.workDir)
	}

	mux := configuredMultiplexer(deps.Exec)
	detached, ok := mux.(core.DetachedSessions)
	pane, paneOK := mux.(core.PaneOps)
	if !ok || !paneOK {
		return fmt.Errorf("multiplexer %q cannot start a session without switching to it (tmux and herdr only, and mp must run inside it)", mux.Name())
	}
	created, err := detached.EnsureDetached(ctx, sessionName, loc.workDir)
	if err != nil {
		return err
	}
	line := commandLine(args)
	if err := pane.SendText(ctx, sessionName, line); err != nil {
		return err
	}

	if flagAgentStartJSON || !cli.IsTerminal() {
		return cli.PrintJSON(map[string]any{
			"piece":         name,
			"session_name":  sessionName,
			"worktree_path": loc.workDir,
			"created":       created,
			"command":       line,
		})
	}
	fmt.Fprintf(os.Stderr, "Started in %s: %s\n", sessionName, line)
	return nil
}

func canonicalPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	return filepath.Clean(p)
}

// commandLine is what gets typed into the pane: one argument verbatim, several
// shell-quoted so each arrives as one word.
func commandLine(args []string) string {
	if len(args) == 1 {
		return args[0]
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = shellQuote(a)
	}
	return strings.Join(quoted, " ")
}

func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r == '-' || r == '_' || r == '.' || r == '/' || r == '=' || r == ':' || r == ',' || r == '@' || r == '+' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
