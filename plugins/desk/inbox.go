package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

const inboxMigration = `
CREATE TABLE inbox (
 seq INTEGER PRIMARY KEY,
 desk TEXT NOT NULL,
 id TEXT NOT NULL UNIQUE,
 sender TEXT NOT NULL,
 created TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 body TEXT
);
CREATE INDEX inbox_pending ON inbox(desk,seq) WHERE body IS NOT NULL;`

type report struct {
	ID      string `json:"id"`
	Sender  string `json:"sender"`
	Created string `json:"created"`
	Body    string `json:"body"`
}

func (s *Store) pending(desk string) ([]report, error) {
	rows, err := s.db.Query("SELECT id,sender,created,body FROM inbox WHERE desk=? AND body IS NOT NULL ORDER BY seq LIMIT 20", desk)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	reports := []report{}
	for rows.Next() {
		var r report
		if err := rows.Scan(&r.ID, &r.Sender, &r.Created, &r.Body); err != nil {
			return nil, err
		}
		reports = append(reports, r)
	}
	return reports, rows.Err()
}

// Keep IDs for retrying an ack after a lost response. An invalid batch changes nothing.
func (s *Store) acknowledge(desk string, ids []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range ids {
		result, err := tx.Exec("UPDATE inbox SET body=NULL WHERE desk=? AND id=?", desk, id)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("unknown message %q on desk %s", id, desk)
		}
	}
	return tx.Commit()
}

func inboxCmd() *cobra.Command {
	root := &cobra.Command{Use: "inbox", Short: "Queue, poll and acknowledge desk reports as JSON"}
	var sender string
	var wait time.Duration
	run := func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		desk, err := resolveDesk(flagDesk, cfg)
		if err != nil {
			return err
		}
		out := json.NewEncoder(cmd.OutOrStdout())
		return withStore(func(s *Store) error {
			switch cmd.Name() {
			case "send":
				const maxBody = 64 << 10
				var input io.Reader = cmd.InOrStdin()
				if len(args) == 1 {
					input = strings.NewReader(args[0])
				}
				body, err := io.ReadAll(io.LimitReader(input, maxBody+1))
				if err != nil {
					return err
				}
				if len(body) > maxBody || !utf8.Valid(body) || strings.TrimSpace(string(body)) == "" {
					return errors.New("expected nonempty UTF-8 text up to 64 KiB")
				}
				if sender == "" {
					dir, err := os.Getwd()
					if err != nil {
						return err
					}
					sender = filepath.Base(dir)
					if pane := os.Getenv("HERDR_PANE_ID"); pane != "" {
						sender = pane + "/" + sender
					}
				}
				id := rand.Text()
				if _, err := s.db.Exec("INSERT INTO inbox(desk,id,sender,body) VALUES(?,?,?,?)", desk, id, sender, string(body)); err != nil {
					return err
				}
				return out.Encode(map[string]string{"queued": id})
			case "ack":
				if err := s.acknowledge(desk, args); err != nil {
					return err
				}
				return out.Encode(map[string][]string{"acknowledged": args})
			default:
				deadline := time.Now().Add(wait)
				for {
					reports, err := s.pending(desk)
					if err != nil {
						return err
					}
					left := time.Until(deadline)
					if len(reports) > 0 || left <= 0 {
						return out.Encode(reports)
					}
					select {
					case <-cmd.Context().Done():
						return cmd.Context().Err()
					case <-time.After(min(time.Second, left)):
					}
				}
			}
		})
	}
	send := &cobra.Command{Use: "send [text]", Short: "Queue one report from an argument or stdin", Args: cobra.MaximumNArgs(1), RunE: run}
	send.Flags().StringVar(&sender, "from", "", "Sender label (defaults to current pane and directory)")
	poll := &cobra.Command{Use: "poll", Short: "Read the oldest 20 pending reports without consuming them", Args: cobra.NoArgs, RunE: run}
	poll.Flags().DurationVar(&wait, "wait", 0, "Wait up to this duration for a report (e.g. 30s)")
	ack := &cobra.Command{Use: "ack <id>...", Short: "Acknowledge specific reports and discard their bodies", Args: cobra.MinimumNArgs(1), RunE: run}
	root.AddCommand(send, poll, ack)
	return root
}
