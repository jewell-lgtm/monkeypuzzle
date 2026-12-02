// mp-desk is the desk plugin: a switchboard for messages to and from the agents
// running in separate pieces. It starts work in a piece, keeps the one-line
// status each agent reports about itself, and shows a board of pieces, the ones
// that need the human first. Topics use desk evidence to plan across pieces.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/jewell-lgtm/monkeypuzzle/pkg/cli"
)

var flagDesk string

var rootCmd = &cobra.Command{
	Use:   "mp desk",
	Short: "A switchboard for delivering messages to and from agents running in separate pieces",
	Long: `The desk keeps one line per piece: the status its agent reports about
itself, beside what mp sees live (agent state, PR). 'mp desk board' lists the
pieces that need you first; 'mp desk go <piece>' takes you there; 'mp desk
start' creates a piece and launches its agent; agents keep their line current
with 'mp desk status set'.

Pieces belong to a desk (--desk, $MP_DESK, default_desk in config, else
"default"). See plugins/desk/README.md.`,
	SilenceUsage: true,
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "topics" {
		rootCmd = topicCmd(true)
		rootCmd.Use = "topics"
		rootCmd.Annotations = map[string]string{cobra.CommandDisplayNameAnnotation: "mp topics"}
		rootCmd.SilenceUsage = true
		rootCmd.SetArgs(os.Args[2:])
	} else {
		rootCmd.AddCommand(startCmd(), statusCmd(), logCmd(), briefCmd(), boardCmd(), goCmd(), topicCmd(false))
	}
	rootCmd.PersistentFlags().StringVar(&flagDesk, "desk", "", "Desk id (default: $MP_DESK, then default_desk in config, then \"default\")")
	if err := rootCmd.ExecuteContext(context.Background()); err != nil {
		os.Exit(1)
	}
}

// wantJSON follows mp: JSON when asked or when nobody is at the terminal.
func wantJSON(flag bool) bool {
	return flag || !cli.IsStdoutTerminal()
}

func withStore(fn func(*Store) error) error {
	store, err := openDefaultStore()
	if err != nil {
		return fmt.Errorf("open desk database: %w", err)
	}
	defer func() { _ = store.Close() }()
	return fn(store)
}
