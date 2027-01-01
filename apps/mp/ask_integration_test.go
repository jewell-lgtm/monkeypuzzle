//go:build integration

package main_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCLI_Ask(t *testing.T) {
	e := setupTestEnv(t)
	defer e.cleanup()
	repo := projectTestRepo(t, e, e.dataDir, filepath.Join(e.tmpDir, "repos"), "alpha")

	run := func(dir, input string, result any, args ...string) {
		t.Helper()
		var stdout, stderr string
		var err error
		if input == "" {
			stdout, stderr, err = e.runInDir(dir, args...)
		} else {
			stdout, stderr, err = e.runInDirWithStdin(dir, input, args...)
		}
		if err != nil {
			t.Fatalf("mp %v: %v\n%s", args, err, stderr)
		}
		if err := json.Unmarshal([]byte(stdout), result); err != nil {
			t.Fatalf("mp %v: %v\n%s", args, err, stdout)
		}
	}
	type question struct {
		Question string    `json:"question"`
		AskedAt  time.Time `json:"asked_at"`
	}
	type result struct {
		Name       string    `json:"name"`
		Worktree   string    `json:"worktree_path"`
		NeedsHuman *question `json:"needs_human"`
	}
	var created result
	run(repo, "", &created, "create", "--name", "waiting", "--skip-switch")
	work := created.Worktree
	subdir := filepath.Join(work, ".monkeypuzzle")

	var first result
	run(subdir, "", &first, "ask", "Which option?", "--json")
	if first.NeedsHuman == nil || first.NeedsHuman.Question != "Which option?" || first.NeedsHuman.AskedAt.IsZero() {
		t.Fatalf("set question = %+v", first.NeedsHuman)
	}

	var replaced result
	run(repo, `{"piece":"waiting","question":"Which option now?"}`, &replaced, "ask")
	if replaced.NeedsHuman == nil || replaced.NeedsHuman.Question != "Which option now?" {
		t.Fatalf("replacement = %+v", replaced.NeedsHuman)
	}
	for _, args := range [][]string{
		{"ask", "--piece", "waiting", "--show", "--json"},
		{"piece", "show", "waiting", "--json"},
	} {
		var shown result
		run(repo, "", &shown, args...)
		if shown.NeedsHuman == nil || *shown.NeedsHuman != *replaced.NeedsHuman {
			t.Fatalf("%v = %+v, want %+v", args, shown.NeedsHuman, replaced.NeedsHuman)
		}
	}

	var listed []result
	run(repo, "", &listed, "list", "--json")
	if len(listed) != 1 || listed[0].Name != "waiting" || listed[0].NeedsHuman == nil || *listed[0].NeedsHuman != *replaced.NeedsHuman {
		t.Fatalf("list = %+v, want waiting with %+v", listed, replaced.NeedsHuman)
	}

	for _, args := range [][]string{{"ask"}, {"ask", " "}, {"ask", "--show", "--clear"}, {"ask", "--clear", "question"}} {
		if _, _, err := e.runInDir(work, args...); err == nil {
			t.Fatalf("mp %v succeeded with invalid input", args)
		}
	}
	if _, stderr, err := e.runInDir(repo, "ask", "Which option?"); err == nil || !strings.Contains(stderr, "inside a piece") {
		t.Fatalf("ask outside a piece: %v\n%s", err, stderr)
	}
	if got, err := exec.Command("git", "-C", work, "status", "--porcelain").Output(); err != nil || len(got) != 0 {
		t.Fatalf("git status after ask: %v\n%s", err, got)
	}

	for _, input := range []string{`{"clear":true}`, `{"show":true}`} {
		var empty map[string]json.RawMessage
		run(work, input, &empty, "ask", "--json")
		if string(empty["needs_human"]) != "null" {
			t.Fatalf("ask %s = %s, want needs_human null", input, empty["needs_human"])
		}
	}
	var status map[string]json.RawMessage
	run(work, "", &status, "piece", "show", "--json")
	if _, exists := status["needs_human"]; exists {
		t.Fatalf("piece show still exposes a question: %s", status["needs_human"])
	}

	for _, verb := range []string{"done", "abandon"} {
		run(work, "", &result{}, "ask", "Should I keep working?")
		run(repo, "", &result{}, verb, "--piece", "waiting")
		if _, err := os.Stat(work); !os.IsNotExist(err) {
			t.Fatalf("%s left the worktree: %v", verb, err)
		}
		run(repo, "", &listed, "list", "--json")
		if len(listed) != 0 {
			t.Fatalf("%s left pieces in list: %+v", verb, listed)
		}
		run(repo, "", &created, "adopt", "waiting", "--name", "waiting")
		var fresh result
		run(work, "", &fresh, "ask", "--show")
		if fresh.NeedsHuman != nil {
			t.Fatalf("%s left a question on the branch: %+v", verb, fresh.NeedsHuman)
		}
	}
}

// The post-checkout hook asks while mp is between reading and writing the
// piece's metadata, as an agent does while someone restructures its stack.
func TestCLI_AskDuringStackChange(t *testing.T) {
	e := setupTestEnv(t)
	defer e.cleanup()
	e.initGitRepo()
	e.initProject("test")
	work := createPiece(t, e, "waiting", "main")
	hook := filepath.Join(strings.TrimSpace(gitOut(t, work, "rev-parse", "--path-format=absolute", "--git-common-dir")), "hooks", "post-checkout")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"stack", "append", "layer"},
		{"branch", "delete", "layer"},
		{"stack", "prepend", "below"},
	} {
		want := "asked during " + strings.Join(args, " ")
		script := "#!/bin/sh\nunset $(git rev-parse --local-env-vars)\ncd '" + work + "' && '" + e.binPath + "' ask '" + want + "' </dev/null >/dev/null\n"
		if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, stderr, err := e.runInDir(work, args...); err != nil {
			t.Fatalf("mp %v: %v\n%s", args, err, stderr)
		}
		if err := os.Remove(hook); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, err := e.runInDir(work, "ask", "--show", "--json")
		if err != nil || !strings.Contains(stdout, want) {
			t.Fatalf("mp %v lost the question: %v\n%s\n%s", args, err, stdout, stderr)
		}
	}
}

func TestCLI_AskPlaced(t *testing.T) {
	e := placedEnv(t, "")
	const response = `{"needs_human":{"question":"fix-auth","asked_at":"2026-01-01T00:00:00Z"}}`
	shimDir, path := sshShim(t, e, response, 0)
	stdout, stderr, err := runProxy(e, path, `{"piece":"fix-auth","question":"fix-auth"}`, nil, "ask", "--json")
	if err != nil || stdout != response {
		t.Fatalf("ask placed: %v\n%s\n%s", err, stdout, stderr)
	}
	argv := shimFile(t, shimDir, "argv")
	if !strings.Contains(argv, `cd '\''`+placedPath+`'\'' && exec '\''mp'\'' '\''ask'\'' '\''--json'\'' '\''--'\'' '\''fix-auth'\''`) {
		t.Fatalf("ask did not forward only the question to the placed worktree:\n%s", argv)
	}
}
