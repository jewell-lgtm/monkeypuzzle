package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jewell-lgtm/monkeypuzzle/pkg/cli"
)

// The work log and the brief are for the piece's own agent: the log is where
// it notes what it did, and the brief is what it was started with. The board
// never shows either.

func logCmd() *cobra.Command {
	var piece string
	var asJSON bool
	var last int
	cmd := &cobra.Command{
		Use:   "log",
		Short: "Append to or read a piece's work log (run by the piece's agent)",
	}
	cmd.PersistentFlags().StringVar(&piece, "piece", "", "Piece name (default: the piece you're in)")
	cmd.PersistentFlags().BoolVar(&asJSON, "json", false, "Output JSON even on a terminal")

	add := &cobra.Command{
		Use:   "add <text...>",
		Short: "Append one line to the piece's work log",
		Long: `Append one line to the piece's work log: what you did, decided or found,
in a sentence. The log stays with the piece on the desk and is deleted with it,
unless the desk's config sends it elsewhere (log.add).`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			text := strings.TrimSpace(strings.Join(args, " "))
			if text == "" {
				return errors.New("nothing to log")
			}
			show, err := currentPiece(cmd.Context(), piece)
			if err != nil {
				return err
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			return withStore(func(s *Store) error {
				e, err := deskEntry(s, show, cfg)
				if err != nil {
					return err
				}
				if err := s.Put(e); err != nil {
					return err
				}
				entry := LogEntry{At: now(), Text: text}
				if add := cfg.Desks[e.Desk].Log.Add; len(add) > 0 {
					env := []string{"MP_DESK_LOG_AT=" + entry.At.Format(time.RFC3339)}
					if _, err := runDeskCommand(cmd.Context(), add, logVars(e, show), nil, text+"\n", os.Stderr, env); err != nil {
						return fmt.Errorf("log command: %w", err)
					}
				} else if err := s.AppendLog(e.PieceID, entry.At, entry.Text); err != nil {
					return err
				}
				if wantJSON(asJSON) {
					return cli.PrintJSON(struct {
						Piece   string `json:"piece"`
						PieceID string `json:"piece_id"`
						LogEntry
					}{e.Piece, e.PieceID, entry})
				}
				fmt.Printf("%s: logged\n", e.Piece)
				return nil
			})
		},
	}
	show := &cobra.Command{
		Use:   "show",
		Short: "Print the piece's work log, oldest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := currentPiece(cmd.Context(), piece)
			if err != nil {
				return err
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			return withStore(func(s *Store) error {
				e, err := s.Get(p.ID)
				if err != nil && !errors.Is(err, errNotFound) {
					return err
				}
				if lc := cfg.Desks[e.Desk].Log; len(lc.Show) > 0 {
					_, err := runDeskCommand(cmd.Context(), lc.Show, logVars(e, p), nil, "", os.Stdout, nil)
					return err
				} else if len(lc.Add) > 0 {
					return fmt.Errorf("desk %s keeps its work log outside the desk (log.add) and has no log.show command to read it", e.Desk)
				}
				entries, err := s.Log(p.ID, last)
				if err != nil {
					return err
				}
				if wantJSON(asJSON) {
					if entries == nil {
						entries = []LogEntry{}
					}
					return cli.PrintJSON(entries)
				}
				for _, e := range entries {
					fmt.Printf("%s  %s\n", e.At.Format("2006-01-02 15:04"), e.Text)
				}
				return nil
			})
		},
	}
	show.Flags().IntVarP(&last, "last", "n", 0, "Only the last n lines")
	cmd.AddCommand(add, show)
	return cmd
}

func logVars(e Entry, show mpPieceShow) launchVars {
	return launchVars{
		desk: e.Desk, worktree: show.WorktreePath, piece: e.Piece, pieceID: e.PieceID,
		project: filepath.Base(e.ProjectRoot), handover: e.Handover, prompt: e.Prompt,
	}
}

func briefCmd() *cobra.Command {
	var piece string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "brief",
		Short: "Print what the piece was started with: its handover's path, or its prompt",
		Long: `Print what 'mp desk start' gave this piece: the handover's absolute path
when it was started from one, else the prompt itself. Run it from the piece's
worktree to get back to the brief after a restart or a compacted context.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := currentPiece(cmd.Context(), piece)
			if err != nil {
				return err
			}
			return withStore(func(s *Store) error {
				e, err := s.Get(p.ID)
				if err != nil && !errors.Is(err, errNotFound) {
					return err
				}
				if e.Handover == "" && e.Prompt == "" {
					return fmt.Errorf("%s was not started by the desk, so it has no brief", p.PieceName)
				}
				if wantJSON(asJSON) {
					return cli.PrintJSON(struct {
						Piece    string `json:"piece"`
						PieceID  string `json:"piece_id"`
						Handover string `json:"handover,omitempty"`
						Prompt   string `json:"prompt,omitempty"`
					}{e.Piece, e.PieceID, e.Handover, e.Prompt})
				}
				if e.Handover != "" {
					fmt.Println(e.Handover)
				} else {
					fmt.Println(e.Prompt)
				}
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&piece, "piece", "", "Piece name (default: the piece you're in)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON even on a terminal")
	return cmd
}
