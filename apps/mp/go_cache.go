package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jewell-lgtm/monkeypuzzle/internal/adapters"
	"github.com/jewell-lgtm/monkeypuzzle/internal/core"
	projectcmd "github.com/jewell-lgtm/monkeypuzzle/internal/core/project"
	"github.com/jewell-lgtm/monkeypuzzle/internal/paths"
)

func loadGoDashboard(ctx context.Context, cached, piecesOnly, jsonOutput bool) ([]dashProject, error) {
	started := time.Now()
	dir, cacheErr := paths.DataDir()
	filename := "go-dashboard.json"
	if piecesOnly {
		filename = "go-pieces.json"
	}
	path := filepath.Join(dir, filename)
	if cached {
		if cacheErr != nil {
			return nil, cacheErr
		}
		var projects []dashProject
		data, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(data, &projects)
		}
		if err != nil {
			return nil, fmt.Errorf("read mp go cache (run again without --cached to refresh): %w", err)
		}
		return projects, nil
	}

	list := projectcmd.List
	if piecesOnly {
		list = projectcmd.ListForPiecePicker
	}
	infos, err := list()
	if err != nil {
		return nil, err
	}
	projects := collectDashboard(ctx, infos, piecesOnly)
	if !piecesOnly && jsonOutput {
		refreshAgentBadges(ctx, projects)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cacheErr != nil {
		fmt.Fprintf(os.Stderr, "warning: could not locate mp go cache: %v\n", cacheErr)
		return projects, nil
	}
	saveGoDashboard(path, projects, started)
	if !piecesOnly {
		saveGoDashboard(filepath.Join(dir, "go-pieces.json"), pieceRowsOnly(projects), started)
	}
	return projects, nil
}

// A full query also refreshes the snapshot used by piece-only pickers.
func pieceRowsOnly(projects []dashProject) []dashProject {
	out := make([]dashProject, len(projects))
	for i, project := range projects {
		project.Branches = nil
		project.Branch = ""
		project.Pieces = slices.Clone(project.Pieces)
		for j, piece := range project.Pieces {
			project.Pieces[j] = dashPiece{
				Name:         piece.Name,
				WorktreePath: piece.WorktreePath,
				SessionName:  piece.SessionName,
				Branch:       piece.Branch,
			}
		}
		out[i] = project
	}
	return out
}

func saveGoDashboard(path string, projects []dashProject, started time.Time) {
	if err := writeGoDashboard(path, projects, started); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not update mp go cache: %v\n", err)
	}
}

// A reader sees either the previous snapshot or the entire new one. The lock
// covers only the write so a slow query can't overwrite a newer published one.
func writeGoDashboard(path string, projects []dashProject, started time.Time) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	unlock, err := adapters.NewOSFS("").LockFile(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	if current, err := os.Stat(path); err == nil && current.ModTime().After(started) {
		return nil
	}
	file, err := os.CreateTemp(dir, ".go-*.json")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	writeErr := json.NewEncoder(file).Encode(projects)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	// Use query start time, so overlapping queries are ordered by when they
	// began reading the registry and worktrees, regardless of completion order.
	if err := os.Chtimes(file.Name(), started, started); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func refreshAgentBadges(ctx context.Context, projects []dashProject) {
	deps := core.NewDeps(adapters.NewOSFS(""), adapters.NewTextOutput(os.Stderr), adapters.NewOSExec(), http.DefaultClient, adapters.SetupNoopLoading())
	for _, project := range projects {
		if project.Host == "" && project.Exists && project.IsProject {
			overlayAgentBadges(ctx, deps, project.Path, project.Pieces)
		}
	}
}
