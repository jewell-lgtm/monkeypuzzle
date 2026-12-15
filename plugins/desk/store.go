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

// LogEntry is one line of a piece's work log, written by its agent.
type LogEntry struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

type Store struct{ db *sql.DB }

// migrations[i] takes the database from schema i to i+1.
var migrations = []string{`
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
CREATE INDEX IF NOT EXISTS pieces_desk ON pieces(desk);`, `
CREATE TABLE IF NOT EXISTS log (
	piece_id TEXT NOT NULL,
	at       INTEGER NOT NULL,
	text     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS log_piece ON log(piece_id, at);`, topicMigration,
	// Schema 4 is also used by installations with topic closing enabled.
	"ALTER TABLE topics ADD COLUMN closed INTEGER NOT NULL DEFAULT 0;",
	inboxMigration,
}

var schemaVersion = len(migrations)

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
	// openStore has one connection and has not published the store yet. Recheck
	// the version under the writer lock in case another process just upgraded it.
	if _, err := s.db.Exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() { _, _ = s.db.Exec("ROLLBACK") }()
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > schemaVersion {
		return fmt.Errorf("desk database changed to a newer schema %d", version)
	}
	for v := version; v < schemaVersion; v++ {
		if _, err := s.db.Exec(migrations[v] + fmt.Sprintf("\nPRAGMA user_version = %d;", v+1)); err != nil {
			return fmt.Errorf("migrate desk database to schema %d: %w", v+1, err)
		}
	}
	_, err := s.db.Exec("COMMIT")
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

// Delete takes the piece off the desk, with its work log.
func (s *Store) Delete(pieceID string) error {
	if _, err := s.db.Exec(`DELETE FROM log WHERE piece_id = ?`, pieceID); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM pieces WHERE piece_id = ?`, pieceID)
	return err
}

// AppendLog adds one line to the piece's work log.
func (s *Store) AppendLog(pieceID string, at time.Time, text string) error {
	_, err := s.db.Exec(`INSERT INTO log (piece_id, at, text) VALUES (?, ?, ?)`, pieceID, at.UnixMilli(), text)
	return err
}

// Log returns the piece's work log, oldest first; the last n lines when n > 0.
func (s *Store) Log(pieceID string, n int) ([]LogEntry, error) {
	q := `SELECT at, text FROM log WHERE piece_id = ? ORDER BY at DESC, rowid DESC`
	args := []any{pieceID}
	if n > 0 {
		q += ` LIMIT ?`
		args = append(args, n)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []LogEntry
	for rows.Next() {
		var at int64
		var e LogEntry
		if err := rows.Scan(&at, &e.Text); err != nil {
			return nil, err
		}
		e.At = time.UnixMilli(at)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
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
