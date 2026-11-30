package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"

	"github.com/jewell-lgtm/monkeypuzzle/internal/paths"
)

// The states an agent reports for its own piece, in the order they matter to
// the human reading the board.
var states = []string{"waiting_on_human", "blocked_on", "held", "working", "done"}

func validState(s string) bool {
	for _, v := range states {
		if v == s {
			return true
		}
	}
	return false
}

// Entry is the desk's record of one piece: which desk it belongs to, how it
// was started, and the status line its agent last reported.
type Entry struct {
	PieceID     string    `json:"piece_id"`
	Desk        string    `json:"desk"`
	ProjectRoot string    `json:"project_root"`
	Piece       string    `json:"piece"`
	State       string    `json:"state,omitempty"`
	Line        string    `json:"line,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
	Handover    string    `json:"handover,omitempty"`
	Prompt      string    `json:"prompt,omitempty"`
	StartedAt   time.Time `json:"started_at"`
}

type Store struct{ db *sql.DB }

const schemaVersion = 1

// stateDir is where the desk keeps its database: mp's data directory, under
// plugins/desk. MP_DATA_DIR moves it, as it moves the rest of mp's data.
func stateDir() (string, error) {
	dir, err := paths.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "plugins", "desk"), nil
}

func openDefaultStore() (*Store, error) {
	dir, err := stateDir()
	if err != nil {
		return nil, err
	}
	return openStore(filepath.Join(dir, "desk.sqlite3"))
}

func openStore(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > schemaVersion {
		return fmt.Errorf("desk database is schema %d; this mp-desk knows %d — upgrade mp-desk", version, schemaVersion)
	}
	if version == schemaVersion {
		return nil
	}
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS pieces (
	piece_id     TEXT PRIMARY KEY,
	desk         TEXT NOT NULL,
	project_root TEXT NOT NULL,
	piece        TEXT NOT NULL,
	state        TEXT NOT NULL DEFAULT '',
	line         TEXT NOT NULL DEFAULT '',
	updated_at   INTEGER NOT NULL,
	handover     TEXT NOT NULL DEFAULT '',
	prompt       TEXT NOT NULL DEFAULT '',
	started_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS pieces_desk ON pieces(desk);
PRAGMA user_version = 1;`)
	return err
}

var errNotFound = errors.New("not on the desk")

func (s *Store) Get(pieceID string) (Entry, error) {
	row := s.db.QueryRow(`SELECT piece_id, desk, project_root, piece, state, line, updated_at, handover, prompt, started_at FROM pieces WHERE piece_id = ?`, pieceID)
	e, err := scanEntry(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, errNotFound
	}
	return e, err
}

// Put writes the whole entry.
func (s *Store) Put(e Entry) error {
	_, err := s.db.Exec(`
INSERT INTO pieces (piece_id, desk, project_root, piece, state, line, updated_at, handover, prompt, started_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(piece_id) DO UPDATE SET
	desk = excluded.desk, project_root = excluded.project_root, piece = excluded.piece,
	state = excluded.state, line = excluded.line, updated_at = excluded.updated_at,
	handover = excluded.handover, prompt = excluded.prompt, started_at = excluded.started_at`,
		e.PieceID, e.Desk, e.ProjectRoot, e.Piece, e.State, e.Line, e.UpdatedAt.UnixMilli(),
		e.Handover, e.Prompt, e.StartedAt.UnixMilli())
	return err
}

func (s *Store) Delete(pieceID string) error {
	_, err := s.db.Exec(`DELETE FROM pieces WHERE piece_id = ?`, pieceID)
	return err
}

// List returns the entries of one desk, or of every desk when desk is "".
func (s *Store) List(desk string) ([]Entry, error) {
	q := `SELECT piece_id, desk, project_root, piece, state, line, updated_at, handover, prompt, started_at FROM pieces`
	var args []any
	if desk != "" {
		q += ` WHERE desk = ?`
		args = append(args, desk)
	}
	rows, err := s.db.Query(q+` ORDER BY started_at`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

type scanner interface{ Scan(...any) error }

func scanEntry(r scanner) (Entry, error) {
	var e Entry
	var updated, started int64
	if err := r.Scan(&e.PieceID, &e.Desk, &e.ProjectRoot, &e.Piece, &e.State, &e.Line, &updated, &e.Handover, &e.Prompt, &started); err != nil {
		return Entry{}, err
	}
	e.UpdatedAt = time.UnixMilli(updated)
	e.StartedAt = time.UnixMilli(started)
	return e, nil
}
