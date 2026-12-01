//go:build integration

package main_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCLI_GoCache(t *testing.T) {
	env := setupTestEnv(t)
	defer env.cleanup()
	if _, stderr, err := env.run("go", "--pieces-only", "--cached"); err == nil || !strings.Contains(stderr, "--cached") {
		t.Fatalf("expected an explicit cache miss, got %v: %s", err, stderr)
	}
	repo := projectTestRepo(t, env, env.dataDir, env.tmpDir, "cache-test")
	assertPieces := func(want string, flags ...string) {
		t.Helper()
		stdout, stderr, err := env.run(append([]string{"go"}, flags...)...)
		if err != nil {
			t.Fatalf("mp go %v: %v: %s", flags, err, stderr)
		}
		var output struct {
			Projects []struct {
				Pieces []struct{ Name string }
			}
		}
		if err := json.Unmarshal([]byte(stdout), &output); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, project := range output.Projects {
			for _, piece := range project.Pieces {
				names = append(names, piece.Name)
			}
		}
		if len(names) != 1 || names[0] != want {
			t.Fatalf("mp go %v got pieces %v, want %q", flags, names, want)
		}
	}

	mpRun(t, env, repo, env.dataDir, "create", "--name", "original", "--skip-switch")
	assertPieces("original", "--json")
	mpRun(t, env, repo, env.dataDir, "abandon", "--piece", "original", "--force")
	mpRun(t, env, repo, env.dataDir, "create", "--name", "changed", "--skip-switch")
	assertPieces("original", "--json", "--cached")
	assertPieces("original", "--pieces-only", "--cached")
	assertPieces("changed", "--pieces-only")
	assertPieces("changed", "--pieces-only", "--cached")
	assertPieces("changed", "--json")
	assertPieces("changed", "--json", "--cached")
}
