//go:build integration

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type deskEnv struct {
	t                   *testing.T
	bin, data, cfg, tmp string
}

func (e deskEnv) run(dir string, args ...string) string {
	e.t.Helper()
	cmd := exec.Command(filepath.Join(e.bin, "mp"), args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"MP_DATA_DIR="+e.data, "MP_CONFIG_DIR="+e.cfg, "MP_DESK=",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		e.t.Fatalf("mp %v in %s: %v\n%s%s", args, dir, err, out, stderr.String())
	}
	return string(out)
}

// try is run for a call that may fail: it returns the combined output and the error.
func (e deskEnv) try(dir string, args ...string) (string, error) {
	cmd := exec.Command(filepath.Join(e.bin, "mp"), args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "MP_DATA_DIR="+e.data, "MP_CONFIG_DIR="+e.cfg, "MP_DESK=")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

type boardJSON struct {
	Pieces []Row `json:"pieces"`
}

// TestDesk_EndToEnd drives the real binaries through mp's plugin dispatch:
// start a piece with a launcher, report a status and a log line and read the
// brief from its worktree, read the board, and watch the row drop off once the
// piece is gone.
func TestDesk_EndToEnd(t *testing.T) {
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	e := deskEnv{t: t, bin: filepath.Join(tmp, "bin"), data: filepath.Join(tmp, "data"), cfg: filepath.Join(tmp, "cfg"), tmp: tmp}

	_, thisFile, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(thisFile), "..", "..")
	for pkg, name := range map[string]string{"./apps/mp": "mp", "./plugins/desk": "mp-desk"} {
		cmd := exec.Command("go", "build", "-o", filepath.Join(e.bin, name), pkg)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", pkg, err, out)
		}
	}

	launched := filepath.Join(tmp, "launched")
	launcher := filepath.Join(tmp, "launcher.sh")
	os.WriteFile(launcher, []byte("#!/bin/sh\necho \"$@\" > "+launched+"\n"), 0o755)
	logger := filepath.Join(tmp, "logger.sh")
	os.WriteFile(logger, []byte(`#!/bin/sh
if [ "$1" = add ]; then
  [ -n "$MP_DESK_LOG_AT" ] && printf -- '- %s\n' "$(cat)" >> "$2"
else
  cat "$2"
fi
`), 0o755)
	os.MkdirAll(filepath.Join(e.cfg, "plugins", "desk"), 0o755)
	os.WriteFile(filepath.Join(e.cfg, "config.json"), []byte(`{"multiplexer":"none","plugins":{"desk":true}}`), 0o644)
	os.WriteFile(filepath.Join(e.cfg, "plugins", "desk", "config.json"),
		[]byte(`{"desks":{"t":{"launcher":["`+launcher+`","{piece_id}","{prompt}"]},
			"h":{"launcher":["`+launcher+`","{piece}","{handover}"],
				"log":{"add":["`+logger+`","add","{handover}"],"show":["`+logger+`","show","{handover}"]}}}}`), 0o644)

	repo := filepath.Join(tmp, "alpha")
	os.MkdirAll(repo, 0o755)
	git(t, repo, "init")
	git(t, repo, "commit", "--allow-empty", "-m", "init")
	git(t, repo, "branch", "-M", "main")
	e.run(repo, "init", "--name", "alpha", "--pr-provider", "github")
	git(t, repo, "add", ".monkeypuzzle")
	git(t, repo, "commit", "-m", "chore: add monkeypuzzle")

	var started startResult
	if err := json.Unmarshal([]byte(e.run(repo, "desk", "--desk", "t", "start", "--name", "add-thing", "--prompt", "add the thing", "--json", "--", "--step", "grill")), &started); err != nil {
		t.Fatal(err)
	}
	if started.Piece != "add-thing" || started.PieceID == "" || started.LaunchError != "" {
		t.Fatalf("start = %+v", started)
	}
	if got, _ := os.ReadFile(launched); strings.TrimSpace(string(got)) != started.PieceID+" add the thing --step grill" {
		t.Errorf("launcher argv = %q", got)
	}

	e.run(repo, "create", "--name", "unmanaged", "--skip-switch")
	e.run(started.WorktreePath, "desk", "status", "set", "waiting_on_human", "GO for #1")
	e.run(started.WorktreePath, "desk", "log", "add", "read the brief")
	var log []LogEntry
	if err := json.Unmarshal([]byte(e.run(started.WorktreePath, "desk", "log", "show")), &log); err != nil || len(log) != 1 || log[0].Text != "read the brief" {
		t.Fatalf("log show = %+v (%v)", log, err)
	}
	var brief struct{ Prompt string }
	if err := json.Unmarshal([]byte(e.run(started.WorktreePath, "desk", "brief")), &brief); err != nil || brief.Prompt != "add the thing" {
		t.Fatalf("brief = %+v (%v)", brief, err)
	}

	var board boardJSON
	json.Unmarshal([]byte(e.run(repo, "desk", "--desk", "t", "board", "--json")), &board)
	if len(board.Pieces) != 1 || board.Pieces[0].Piece != "add-thing" || !board.Pieces[0].NeedsYou || board.Pieces[0].Line != "GO for #1" {
		t.Fatalf("desk board = %+v", board.Pieces)
	}
	json.Unmarshal([]byte(e.run(repo, "desk", "board", "--all", "--json")), &board)
	if len(board.Pieces) != 2 || board.Pieces[1].Piece != "unmanaged" || board.Pieces[1].Stale != "no status" {
		t.Fatalf("board --all = %+v", board.Pieces)
	}

	handover := filepath.Join(tmp, "unmanaged.md")
	os.WriteFile(handover, []byte("# Unmanaged\n"), 0o644)
	if out, err := e.try(repo, "desk", "--desk", "h", "start", "--name", "unmanaged", "--handover", handover); err == nil || !strings.Contains(out, "--piece") {
		t.Fatalf("starting an existing piece without --piece should point at --piece, got %v: %s", err, out)
	}
	var taken startResult
	if err := json.Unmarshal([]byte(e.run(repo, "desk", "--desk", "h", "start", "--piece", "unmanaged", "--handover", handover, "--json")), &taken); err != nil {
		t.Fatal(err)
	}
	if taken.Piece != "unmanaged" || taken.PieceID == "" || taken.LaunchError != "" {
		t.Fatalf("start --piece = %+v", taken)
	}
	if got, _ := os.ReadFile(launched); strings.TrimSpace(string(got)) != "unmanaged "+handover {
		t.Errorf("launcher argv for an existing piece = %q", got)
	}
	if out, err := e.try(repo, "desk", "--desk", "t", "start", "--piece", "unmanaged", "--prompt", "x"); err == nil || !strings.Contains(out, "is on desk h") {
		t.Fatalf("a piece on another desk should be refused, got %v: %s", err, out)
	}
	e.run(taken.WorktreePath, "desk", "log", "add", "wrote it down")
	if got, _ := os.ReadFile(handover); string(got) != "# Unmanaged\n- wrote it down\n" {
		t.Errorf("log add should go through the desk's log command, handover = %q", got)
	}
	if got := e.run(taken.WorktreePath, "desk", "log", "show"); got != "# Unmanaged\n- wrote it down\n" {
		t.Errorf("log show should run the desk's show command, got %q", got)
	}
	e.run(taken.WorktreePath, "desk", "status", "clear")

	e.run(repo, "abandon", "add-thing", "--force")
	board = boardJSON{}
	json.Unmarshal([]byte(e.run(repo, "desk", "--desk", "t", "board", "--json")), &board)
	if len(board.Pieces) != 0 {
		t.Fatalf("an abandoned piece should drop off, board = %+v", board.Pieces)
	}
	var left []Entry
	store, err := openStore(filepath.Join(e.data, "plugins", "desk", "desk.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if left, _ = store.List(""); len(left) != 0 {
		t.Errorf("the abandoned piece's entry should be deleted, left %+v", left)
	}
}
