//go:build integration

package main

import (
	"encoding/json"
	"github.com/jewell-lgtm/monkeypuzzle/internal/adapters"
	piececmd "github.com/jewell-lgtm/monkeypuzzle/internal/core/piece"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

type deskEnv struct {
	t                   *testing.T
	bin, data, cfg, tmp string
	env                 []string
}

func (e deskEnv) run(dir string, args ...string) string {
	e.t.Helper()
	cmd := exec.Command(filepath.Join(e.bin, "mp"), args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"MP_DATA_DIR="+e.data, "MP_CONFIG_DIR="+e.cfg, "MP_DESK=", "MP_HISTORY_FILE="+filepath.Join(e.data, "history.jsonl"),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
	cmd.Env = append(cmd.Env, e.env...)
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
	cmd.Env = append(os.Environ(), "MP_DATA_DIR="+e.data, "MP_CONFIG_DIR="+e.cfg, "MP_DESK=", "MP_HISTORY_FILE="+filepath.Join(e.data, "history.jsonl"))
	cmd.Env = append(cmd.Env, e.env...)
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
	if got := strings.TrimSpace(e.run(repo, "desk", "go", taken.PieceID)); got != taken.WorktreePath {
		t.Errorf("go to a piece without a live agent returned %q, want %q", got, taken.WorktreePath)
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
	testDeskTopic(t, e, repo)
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

func testDeskTopic(t *testing.T, e deskEnv, repo string) {
	t.Helper()
	var local, placed mpCreated
	if err := json.Unmarshal([]byte(e.run(repo, "create", "--name", "topic-member", "--skip-switch", "--json")), &local); err != nil {
		t.Fatal(err)
	}

	// The box has its own registry, config, history and desk database.
	box := e
	box.data = filepath.Join(e.tmp, "box-data")
	box.cfg = filepath.Join(e.tmp, "box-config")
	boxRepo := filepath.Join(e.tmp, "beta")
	mustWrite := func(path, text string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(boxRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, boxRepo, "init", "-b", "main")
	git(t, boxRepo, "commit", "--allow-empty", "-m", "init")
	mustWrite(filepath.Join(box.cfg, "config.json"), `{"multiplexer":"none","plugins":{"desk":true}}`, 0o644)
	box.run(boxRepo, "init", "--name", "beta", "--pr-provider", "github")
	git(t, boxRepo, "add", ".monkeypuzzle")
	git(t, boxRepo, "commit", "-m", "configure project")
	if err := json.Unmarshal([]byte(box.run(boxRepo, "create", "--name", "remote-member", "--skip-switch", "--json")), &placed); err != nil {
		t.Fatal(err)
	}
	reader := filepath.Join(e.tmp, "reader")
	mustWrite(reader, "#!/bin/sh\nprintf '%s\\n' 'box work log line'\n", 0o755)
	writeDeskConfig := func(e deskEnv, cfg any) {
		t.Helper()
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		mustWrite(filepath.Join(e.cfg, "plugins", "desk", "config.json"), string(data), 0o644)
	}
	writeDeskConfig(box, Config{Desks: map[string]DeskConfig{"t": {Log: LogConfig{Show: []string{reader}}}}})
	box.run(placed.WorktreePath, "desk", "--desk", "t", "status", "set", "waiting_on_human", "review the box")

	if err := piececmd.UpdatePlacements(repo, adapters.NewOSFS(""), func(p piececmd.Placements) error {
		p["remote-member"] = piececmd.Placement{Box: "build-box", RemoteProject: boxRepo, RemotePath: placed.WorktreePath}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	down := filepath.Join(e.tmp, "box-offline")
	ssh := `#!/bin/sh
[ ! -f "$TEST_BOX_DOWN" ] || exit 255
[ "$#" -eq 7 ] || exit 2
[ "$6" = build-box ] || exit 2
export MP_DATA_DIR="$TEST_BOX_DATA" MP_CONFIG_DIR="$TEST_BOX_CONFIG" MP_HISTORY_FILE="$TEST_BOX_DATA/history.jsonl"
exec sh -c "$7"
`
	mustWrite(filepath.Join(e.bin, "ssh"), ssh, 0o755)
	e.env = append(e.env, "PATH="+e.bin+string(os.PathListSeparator)+os.Getenv("PATH"), "MP_REMOTE_BIN="+filepath.Join(e.bin, "mp"),
		"TEST_BOX_DATA="+box.data, "TEST_BOX_CONFIG="+box.cfg, "TEST_BOX_DOWN="+down)

	var calls atomic.Int32
	var failure atomic.Bool
	sawPrevious := atomic.Bool{}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		input, _ := io.ReadAll(r.Body)
		for _, want := range []string{"deliver a larger outcome", "topic-member", "member log line", "box work log line"} {
			if !strings.Contains(string(input), want) {
				t.Errorf("model input missing %q in %s", want, input)
			}
		}
		for _, forbidden := range []string{"private piece brief", `"tools"`, boxRepo, local.WorktreePath, "piece on another desk"} {
			if strings.Contains(string(input), forbidden) {
				t.Errorf("model input contains %q", forbidden)
			}
		}
		if strings.Contains(string(input), "previous_plan") {
			sawPrevious.Store(true)
		}
		if failure.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		content := "Topic reply"
		if strings.Contains(string(input), `\"question\"`) {
			content = "Topic answer"
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"`+content+`"},"finish_reason":"stop"}]}`)
	}))
	defer model.Close()
	writeDeskConfig(e, Config{Desks: map[string]DeskConfig{"t": {TopicModel: topicModelConfig{Endpoint: model.URL, Model: "test"}, Launcher: []string{"true"}}}})
	run := func(args ...string) string {
		return e.run(repo, append([]string{"desk", "--desk", "t", "topic"}, args...)...)
	}
	savedPlan := func() string {
		var view topicView
		if err := json.Unmarshal([]byte(run("show", "delivery", "--json")), &view); err != nil {
			t.Fatal(err)
		}
		if view.RefreshedAt == nil {
			return view.Plan
		}
		return view.RefreshedAt.String() + " " + view.Plan
	}
	e.run(repo, "desk", "--desk", "t", "start", "--piece", "topic-member", "--prompt", "private piece brief")
	e.run(local.WorktreePath, "desk", "--desk", "t", "log", "add", "member log line")
	e.run(local.WorktreePath, "desk", "--desk", "t", "status", "set", "working", "coding")
	e.run(repo, "topics", "--desk", "t", "create", "delivery", "--brief", "deliver a larger outcome")
	if got, want := e.run(repo, "topics", "--desk", "t"), run("list"); got != want {
		t.Fatalf("piped mp topics = %s, desk topic list = %s", got, want)
	}
	e.run(repo, "plugin", "disable", "desk")
	if got, err := e.try(repo, "topics"); err == nil || !strings.Contains(got, "unknown command") {
		t.Fatalf("mp topics with desk off = %s, %v", got, err)
	}
	e.run(repo, "plugin", "enable", "desk")
	run("add", "delivery", local.ID)
	run("add", "delivery", "alpha/remote-member")
	var board boardJSON
	if err := json.Unmarshal([]byte(e.run(repo, "desk", "--desk", "t", "board", "--json")), &board); err != nil {
		t.Fatal(err)
	}
	if len(board.Pieces) != 2 || board.Pieces[0].PieceID != placed.ID || !board.Pieces[0].NeedsYou ||
		board.Pieces[0].Topic != "delivery" || board.Pieces[1].Topic != "delivery" {
		t.Fatalf("topic board: %+v", board.Pieces)
	}
	if calls.Load() != 0 {
		t.Fatal("board should never call the model")
	}
	if got := run("refresh", "delivery"); !strings.Contains(got, "Topic reply") {
		t.Fatal(got)
	}
	run("refresh", "delivery")
	if !sawPrevious.Load() {
		t.Fatal("second refresh omitted previous plan")
	}
	before := savedPlan()
	if !strings.Contains(before, "Topic reply") {
		t.Fatalf("refresh did not save the plan: %q", before)
	}
	if got := run("ask", "delivery", "what next?"); !strings.Contains(got, "Topic answer") {
		t.Fatal(got)
	}
	if got := savedPlan(); got != before {
		t.Fatalf("ask changed saved plan: %s", got)
	}
	failure.Store(true)
	if out, err := e.try(repo, "desk", "--desk", "t", "topic", "refresh", "delivery"); err == nil || !strings.Contains(out, "HTTP 502") {
		t.Fatalf("expected provider failure, got %v %s", err, out)
	}
	if got := savedPlan(); got != before {
		t.Fatalf("failed refresh changed saved plan: %s", got)
	}

	mustWrite(down, "offline", 0o644)
	if got := run("show", "delivery"); !strings.Contains(got, "source unavailable") || !strings.Contains(got, "member log line") {
		t.Fatal(got)
	}
	if err := os.Remove(down); err != nil {
		t.Fatal(err)
	}
	box.run(placed.WorktreePath, "desk", "--desk", "private", "status", "set", "working", "piece on another desk")
	if got := run("show", "delivery"); strings.Contains(got, "piece on another desk") || strings.Contains(got, "box work log line") || !strings.Contains(got, "on another desk") {
		t.Fatal(got)
	}
	e.run(repo, "abandon", "topic-member", "--force", "--delete-branch")
	e.run(repo, "create", "--name", "topic-member", "--skip-switch", "--json")
	if got := run("show", "delivery"); !strings.Contains(got, "piece.abandoned") || !strings.Contains(got, local.ID) {
		t.Fatal(got)
	}
	e.run(repo, "desk", "board", "--all", "--json")
}
