//go:build integration

package main_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLI_GoCache(t *testing.T) {
	env := setupTestEnv(t)
	defer env.cleanup()
	if _, stderr, err := env.run("go", "--pieces-only", "--cached"); err == nil || !strings.Contains(stderr, "--cached") {
		t.Fatalf("expected an explicit cache miss, got %v: %s", err, stderr)
	}
	env.initProject("cache-test")
	pieces := filepath.Join(env.tmpDir, ".monkeypuzzle", "pieces")
	setPiece := func(old, name string) {
		t.Helper()
		if old != "" {
			if err := os.Rename(filepath.Join(pieces, old), filepath.Join(pieces, name)); err != nil {
				t.Fatal(err)
			}
		} else if err := os.MkdirAll(filepath.Join(pieces, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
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

	setPiece("", "original")
	assertPieces("original", "--json")
	setPiece("original", "changed")
	assertPieces("original", "--json", "--cached")
	assertPieces("original", "--pieces-only", "--cached")
	assertPieces("changed", "--pieces-only")
	assertPieces("changed", "--pieces-only", "--cached")
	assertPieces("changed", "--json")
	assertPieces("changed", "--json", "--cached")
}
