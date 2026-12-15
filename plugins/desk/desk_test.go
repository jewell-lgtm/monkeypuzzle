package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func TestStore_RoundTripAndMigrate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d", "desk.sqlite3")
	s, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.UnixMilli(1_700_000_000_000)
	e := Entry{PieceID: "P1", Desk: "team", ProjectRoot: "/r", Piece: "x", State: "working", Line: "on it", UpdatedAt: t0, StartedAt: t0, Handover: "/h.md"}
	if err := s.Put(e); err != nil {
		t.Fatal(err)
	}
	e.State, e.Line = "waiting_on_human", "GO for #1"
	if err := s.Put(e); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	s, err = openStore(path) // reopen: migration is idempotent
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	got, err := s.Get("P1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, e) {
		t.Errorf("Get = %+v, want %+v", got, e)
	}
	if list, _ := s.List("other"); len(list) != 0 {
		t.Errorf("List(other) = %v, want none", list)
	}
	if list, _ := s.List(""); len(list) != 1 {
		t.Errorf("List(all) = %v, want one", list)
	}
	if err := s.Delete("P1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("P1"); err != errNotFound {
		t.Errorf("Get after delete = %v, want errNotFound", err)
	}
}

func listOf(projects ...string) mpListAll {
	var l mpListAll
	_ = json.Unmarshal([]byte(`{"projects":[`+strings.Join(projects, ",")+`]}`), &l)
	return l
}

func TestBuildBoard_OrderFlagsAndPruning(t *testing.T) {
	t0 := time.Unix(1000, 0)
	list := listOf(
		`{"name":"alpha","path":"/alpha","pieces":[
			{"id":"A1","name":"waits"},{"id":"A2","name":"perm"},{"id":"A3","name":"busy"},
			{"id":"A4","name":"quiet"},{"id":"A5","name":"finished"},{"id":"A6","name":"ghost"},
			{"id":"A7","name":"blocked-on"},{"id":"A8","name":"elsewhere"}]}`,
		`{"name":"broken","path":"/broken","error":"boom","pieces":[]}`,
	)
	agents := mpAgentList{Agents: []mpAgent{
		{Project: "alpha", Piece: "perm", Status: "blocked", Pane: "%1"},
		{Project: "alpha", Piece: "busy", Status: "idle"},
		{Project: "alpha", Piece: "busy", Status: "working", Pane: "%2"},
	}}
	var goView mpGo
	_ = json.Unmarshal([]byte(`{"projects":[{"name":"alpha","pieces":[{"name":"waits","pr_number":12,"pr_draft":true}]}]}`), &goView)
	entries := []Entry{
		{PieceID: "A1", Desk: "team", ProjectRoot: "/alpha", Piece: "waits", State: "waiting_on_human", Line: "GO for #12", UpdatedAt: t0},
		{PieceID: "A2", Desk: "team", ProjectRoot: "/alpha", Piece: "perm", State: "working", UpdatedAt: t0},
		{PieceID: "A3", Desk: "team", ProjectRoot: "/alpha", Piece: "busy", State: "working", UpdatedAt: t0},
		{PieceID: "A5", Desk: "team", ProjectRoot: "/alpha", Piece: "finished", State: "done", UpdatedAt: t0},
		{PieceID: "A6", Desk: "team", ProjectRoot: "/alpha", Piece: "ghost", State: "working", UpdatedAt: t0},
		{PieceID: "A7", Desk: "team", ProjectRoot: "/alpha", Piece: "blocked-on", State: "blocked_on", Line: "Lily", UpdatedAt: t0},
		{PieceID: "GONE", Desk: "team", ProjectRoot: "/alpha", Piece: "merged"},
		{PieceID: "KEEP", Desk: "team", ProjectRoot: "/broken", Piece: "unknown"},
		{PieceID: "A8", Desk: "other", ProjectRoot: "/alpha", Piece: "elsewhere"},
	}

	rows, gone := buildBoard(boardInput{List: list, Agents: agents, Go: goView, Entries: entries, Desk: "team"})
	var order []string
	for _, r := range rows {
		order = append(order, r.Piece)
	}
	if want := []string{"perm", "waits", "blocked-on", "busy", "ghost", "finished"}; !reflect.DeepEqual(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
	byName := map[string]Row{}
	for _, r := range rows {
		byName[r.Piece] = r
	}
	if r := byName["waits"]; !r.NeedsYou || r.PRNumber != 12 || !r.PRDraft || r.Line != "GO for #12" {
		t.Errorf("waits row = %+v", r)
	}
	if r := byName["perm"]; !r.NeedsYou || r.Agent != "blocked" || r.Pane != "%1" {
		t.Errorf("a blocked agent needs you whatever its line says: %+v", r)
	}
	if r := byName["busy"]; r.Agent != "working" || r.Stale != "" {
		t.Errorf("busy should take its most severe agent and not be stale: %+v", r)
	}
	if r := byName["ghost"]; r.Stale != "says working, no live agent" {
		t.Errorf("ghost should be stale, got %+v", r)
	}
	if len(gone) != 1 || gone[0].PieceID != "GONE" {
		t.Errorf("gone = %+v, want only GONE (a project that failed to list keeps its entries)", gone)
	}

	all, _ := buildBoard(boardInput{List: list, Agents: agents, Go: goView, Entries: entries})
	if len(all) != 8 {
		t.Fatalf("--all should show every listed piece, got %d", len(all))
	}
	for _, r := range all {
		if r.Piece == "quiet" && (r.Stale != "no status" || r.Desk != "") {
			t.Errorf("quiet = %+v, want no status and no desk", r)
		}
	}
}

func TestExpandLauncher(t *testing.T) {
	home, _ := os.UserHomeDir()
	got := expandLauncher(
		[]string{"~/bin/dispatch", "--worktree", "{worktree}", "--handover={handover}", "{prompt}"},
		map[string]string{"worktree": "/w", "handover": "/h.md", "prompt": "do {worktree}"},
		[]string{"--step", "grill"})
	want := []string{filepath.Join(home, "bin/dispatch"), "--worktree", "/w", "--handover=/h.md", "do {worktree}", "--step", "grill"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("expandLauncher = %q, want %q", got, want)
	}
}

func TestResolveDeskAndSlug(t *testing.T) {
	t.Setenv("MP_DESK", "")
	if d, _ := resolveDesk("", Config{}); d != "default" {
		t.Errorf("default desk = %q", d)
	}
	if d, _ := resolveDesk("", Config{DefaultDesk: "team"}); d != "team" {
		t.Errorf("config desk = %q", d)
	}
	t.Setenv("MP_DESK", "freelance")
	if d, _ := resolveDesk("", Config{DefaultDesk: "team"}); d != "freelance" {
		t.Errorf("env desk = %q", d)
	}
	if d, _ := resolveDesk("x", Config{}); d != "x" {
		t.Errorf("flag desk = %q", d)
	}
	if _, err := resolveDesk("Bad Desk", Config{}); err == nil {
		t.Error("invalid desk id should error")
	}
	if s := slugFromPath("/v/handovers/PR1414 Risikocenter_latency.md"); s != "pr1414-risikocenter-latency" {
		t.Errorf("slug = %q", s)
	}
}

// fakeMP answers the mp calls the desk makes and records them.
type fakeMP struct {
	calls  [][]string
	dirs   []string
	answer func(args []string) string
}

func (f *fakeMP) run(_ context.Context, dir string, _ []string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	f.dirs = append(f.dirs, dir)
	return []byte(f.answer(args)), nil
}

func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("MP_DATA_DIR", t.TempDir())
	t.Setenv("MP_CONFIG_DIR", t.TempDir())
	t.Setenv("MP_DESK", "")
	flagDesk = ""
	old := mp
	t.Cleanup(func() { mp = old })
}

func TestStart_DefaultLauncherAndStatus(t *testing.T) {
	isolate(t)
	handover := filepath.Join(t.TempDir(), "fix-login.md")
	if err := os.WriteFile(handover, []byte("# brief"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fakeMP{answer: func(args []string) string {
		switch args[0] {
		case "create":
			return `{"id":"ID1","name":"fix-login","worktree_path":"/alpha/.monkeypuzzle/pieces/fix-login","session_name":"mp/alpha/fix-login"}`
		case "list":
			return `{"projects":[{"name":"alpha","path":"/alpha","pieces":[{"id":"ID1","name":"fix-login"}]}]}`
		case "status":
			return `{"in_piece":true,"id":"ID1","piece_name":"fix-login","repo_root":"/alpha"}`
		}
		return `{}`
	}}
	mp = f.run
	flagDesk = "team"

	if err := runStart(context.Background(), startInput{handover: handover, json: true}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"create", "--skip-switch", "--json", "--name", "fix-login"}; !reflect.DeepEqual(f.calls[0], want) {
		t.Errorf("create call = %q, want %q", f.calls[0], want)
	}
	last := f.calls[len(f.calls)-1]
	if want := []string{"agent", "start", "--json", "--", "claude", "Read the handover at " + handover + " and work it."}; !reflect.DeepEqual(last, want) {
		t.Errorf("launch call = %q, want %q", last, want)
	}
	if f.dirs[len(f.dirs)-1] != "/alpha/.monkeypuzzle/pieces/fix-login" {
		t.Errorf("agent start should run in the worktree, ran in %q", f.dirs[len(f.dirs)-1])
	}

	flagDesk = ""
	if err := runStatusSet(context.Background(), "", "waiting_on_human", "GO for #3", true); err != nil {
		t.Fatal(err)
	}
	err := withStore(func(s *Store) error {
		e, err := s.Get("ID1")
		if err != nil {
			return err
		}
		if e.Desk != "team" || e.State != "waiting_on_human" || e.Line != "GO for #3" || e.Handover != handover {
			t.Errorf("entry = %+v; a status write keeps the desk and handover", e)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStart_ConfiguredLauncherGetsArgsAndStdin(t *testing.T) {
	isolate(t)
	out := filepath.Join(t.TempDir(), "launch")
	script := filepath.Join(t.TempDir(), "launcher.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n{ echo \"$@\"; pwd; cat; echo \"$MP_DESK $MP_DESK_PIECE_ID\"; } > "+out+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	wt := t.TempDir()
	cfgDir := os.Getenv("MP_CONFIG_DIR")
	if err := os.MkdirAll(filepath.Join(cfgDir, "plugins", "desk"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"default_desk":"team","desks":{"team":{"launcher":["` + script + `","--worktree","{worktree}","--piece={piece}"]}}}`
	if err := os.WriteFile(filepath.Join(cfgDir, "plugins", "desk", "config.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	mp = (&fakeMP{answer: func(args []string) string {
		if args[0] == "list" {
			return `{"projects":[{"name":"alpha","path":"/alpha","pieces":[{"id":"ID2","name":"add-x"}]}]}`
		}
		return `{"id":"ID2","name":"add-x","worktree_path":"` + wt + `"}`
	}}).run

	if err := runStart(context.Background(), startInput{prompt: "add x", extra: []string{"--step", "grill"}, json: true}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	realWT, _ := filepath.EvalSymlinks(wt)
	want := "--worktree " + wt + " --piece=add-x --step grill\n" + realWT + "\nadd x\nteam ID2\n"
	if string(data) != want {
		t.Errorf("launcher saw:\n%s\nwant:\n%s", data, want)
	}
	if err := os.Remove(script); err != nil {
		t.Fatal(err)
	}
	if err := runStart(context.Background(), startInput{prompt: "add x", json: true}); err == nil || !strings.Contains(err.Error(), "launch failed") {
		t.Fatalf("expected launch failure: %v", err)
	}
	if err := withStore(func(s *Store) error {
		e, err := s.Get("ID2")
		if err == nil && (e.State != "held" || e.Prompt != "add x") {
			t.Errorf("failed launch left %+v", e)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

}

func TestStatusSet_RejectsMissingLine(t *testing.T) {
	cmd := statusCmd()
	cmd.SetArgs([]string{"set", "waiting_on_human"})
	cmd.SetOut(new(strings.Builder))
	cmd.SetErr(new(strings.Builder))
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "needs a line") {
		t.Errorf("err = %v, want needs a line", err)
	}
}

// TestStore_WorkLogAndUpgrade opens a schema-1 database, as the first desk
// release wrote it, and checks it upgrades in place with its rows kept, then
// that the log keeps order, honours a limit and goes with the piece.
func TestStore_WorkLogAndUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desk.sqlite3")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db}
	if _, err := db.Exec(migrations[0] + " PRAGMA user_version = 1;"); err != nil {
		t.Fatal(err)
	}
	t0 := time.UnixMilli(1_700_000_000_000)
	if err := s.Put(Entry{PieceID: "P1", Desk: "team", ProjectRoot: "/r", Piece: "x", UpdatedAt: t0, StartedAt: t0}); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	s, err = openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != schemaVersion {
		t.Fatalf("user_version = %d (%v), want %d", version, err, schemaVersion)
	}
	if _, err := s.Get("P1"); err != nil {
		t.Fatalf("the upgrade should keep existing pieces: %v", err)
	}

	for i, text := range []string{"one", "two", "three"} {
		if err := s.AppendLog("P1", t0.Add(time.Duration(i)*time.Minute), text); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AppendLog("P2", t0, "another piece"); err != nil {
		t.Fatal(err)
	}
	all, _ := s.Log("P1", 0)
	if got := texts(all); !reflect.DeepEqual(got, []string{"one", "two", "three"}) {
		t.Errorf("Log = %q, want oldest first", got)
	}
	tail, _ := s.Log("P1", 2)
	if got := texts(tail); !reflect.DeepEqual(got, []string{"two", "three"}) {
		t.Errorf("Log(last 2) = %q", got)
	}
	if err := s.Delete("P1"); err != nil {
		t.Fatal(err)
	}
	if left, _ := s.Log("P1", 0); len(left) != 0 {
		t.Errorf("deleting the piece should delete its log, left %v", left)
	}
	if other, _ := s.Log("P2", 0); len(other) != 1 {
		t.Errorf("another piece's log should stay, got %v", other)
	}
}

func texts(es []LogEntry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.Text)
	}
	return out
}

// TestLogAndBrief_FromThePiece runs the agent's two calls through cobra: log
// add adopts a piece that was not started by the desk, and brief gives the
// handover path or the prompt (JSON, since stdout is a pipe), and refuses a
// piece with neither.
func TestLogAndBrief_FromThePiece(t *testing.T) {
	isolate(t)
	pieceID := "ID1"
	mp = (&fakeMP{answer: func(args []string) string {
		return `{"in_piece":true,"id":"` + pieceID + `","piece_name":"p","repo_root":"/alpha"}`
	}}).run
	run := func(args ...string) (string, error) {
		cmd := &cobra.Command{Use: "mp desk", SilenceUsage: true, SilenceErrors: true}
		cmd.PersistentFlags().StringVar(&flagDesk, "desk", "", "")
		cmd.AddCommand(logCmd(), briefCmd())
		cmd.SetArgs(args)
		return captureStdout(t, func() error { return cmd.Execute() })
	}

	if _, err := run("--desk", "home", "log", "add", "wrote", "the", "migration"); err != nil {
		t.Fatal(err)
	}
	out, err := run("log", "show", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var log []LogEntry
	if err := json.Unmarshal([]byte(out), &log); err != nil || len(log) != 1 || log[0].Text != "wrote the migration" {
		t.Fatalf("log show = %s (%v)", out, err)
	}
	if err := withStore(func(s *Store) error {
		e, err := s.Get(pieceID)
		if err == nil && (e.Desk != "home" || e.State != "") {
			t.Errorf("a first log line should put the piece on the desk with no status, got %+v", e)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := run("brief"); err == nil || !strings.Contains(err.Error(), "not started by the desk") {
		t.Errorf("brief of a piece the desk did not start = %v", err)
	}

	t0 := now()
	if err := withStore(func(s *Store) error {
		if err := s.Put(Entry{PieceID: "H", Desk: "home", Piece: "h", Handover: "/notes/h.md", StartedAt: t0, UpdatedAt: t0}); err != nil {
			return err
		}
		return s.Put(Entry{PieceID: "P", Desk: "home", Piece: "q", Prompt: "add dark mode", StartedAt: t0, UpdatedAt: t0})
	}); err != nil {
		t.Fatal(err)
	}
	type brief struct{ Handover, Prompt string }
	for id, want := range map[string]brief{"H": {Handover: "/notes/h.md"}, "P": {Prompt: "add dark mode"}} {
		pieceID = id
		out, err := run("brief")
		var got brief
		if err != nil || json.Unmarshal([]byte(out), &got) != nil || got != want {
			t.Errorf("brief of %s = %s (%v), want %+v", id, out, err, want)
		}
	}
}

// captureStdout runs fn with os.Stdout sent to a pipe and returns what it
// printed. Stdout is then not a terminal, so commands print JSON unless they
// print plain text regardless.
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	runErr := fn()
	os.Stdout = old
	_ = w.Close()
	out, _ := io.ReadAll(r)
	return string(out), runErr
}
