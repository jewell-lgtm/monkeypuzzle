package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jewell-lgtm/monkeypuzzle/internal/paths"
)

func TestGoDashboardLoader_CachedOnlyForFirstLoad(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(paths.EnvDataDir, dir)
	if err := writeGoDashboard(filepath.Join(dir, "go-dashboard.json"), []dashProject{{Pieces: []dashPiece{{Name: "saved"}}}}, time.Now()); err != nil {
		t.Fatal(err)
	}

	load := goDashboardLoader(context.Background(), true)
	first, err := load()
	if err != nil || len(first) != 1 {
		t.Fatalf("first load = %v, %v; want the saved snapshot", first, err)
	}
	// The registry is empty, so a fresh query finds no projects.
	again, err := load()
	if err != nil || len(again) != 0 {
		t.Fatalf("reload after an action = %v, %v; want a fresh query", again, err)
	}
}

func TestWriteGoDashboard_KeepsSnapshotFromLaterQuery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "go-pieces.json")
	earlier := time.Now()
	later := earlier.Add(time.Second)
	if err := writeGoDashboard(path, []dashProject{{Pieces: []dashPiece{{Name: "later"}}}}, later); err != nil {
		t.Fatal(err)
	}
	if err := writeGoDashboard(path, []dashProject{{Pieces: []dashPiece{{Name: "earlier"}}}}, earlier); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved []dashProject
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || len(saved[0].Pieces) != 1 || saved[0].Pieces[0].Name != "later" {
		t.Fatalf("snapshot = %s; want the later query's", data)
	}
}
