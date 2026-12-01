package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// mpRunner runs mp in dir and returns its stdout. Tests replace it.
type mpRunner func(ctx context.Context, dir string, env []string, args ...string) ([]byte, error)

// mpBinary is the mp that launched this plugin, else mp on PATH.
func mpBinary() string {
	if bin := os.Getenv("MP_BIN"); bin != "" {
		return bin
	}
	return "mp"
}

func runMP(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, mpBinary(), args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, fmt.Errorf("mp %s: %s", strings.Join(args, " "), msg)
	}
	return out, nil
}

func decode[T any](out []byte, err error) (T, error) {
	var v T
	if err != nil {
		return v, err
	}
	if jerr := json.Unmarshal(out, &v); jerr != nil {
		return v, fmt.Errorf("unexpected mp output: %w", jerr)
	}
	return v, nil
}

// mpPiece is one row of `mp list --flat --all --json`.
type mpPiece struct {
	Parent       string `json:"parent"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	WorktreePath string `json:"worktree_path"`
	SessionName  string `json:"session_name"`
	HasSession   bool   `json:"has_session"`
	AgentStatus  string `json:"agent_status"`
	Host         string `json:"host"`
	State        string `json:"state"`
}

type mpListAll struct {
	Projects []struct {
		Name   string    `json:"name"`
		Path   string    `json:"path"`
		Error  string    `json:"error"`
		Pieces []mpPiece `json:"pieces"`
	} `json:"projects"`
}

// mpAgent is one row of `mp agent list --all --json`.
type mpAgent struct {
	Project string `json:"project"`
	Piece   string `json:"piece"`
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Status  string `json:"status"`
	Pane    string `json:"pane"`
}

type mpAgentList struct {
	Agents []mpAgent `json:"agents"`
}

// mpGo is the part of `mp go --json` the board needs: the PR each piece has.
type mpGo struct {
	Projects []struct {
		Name   string `json:"name"`
		Pieces []struct {
			Name     string `json:"name"`
			PRNumber int    `json:"pr_number"`
			PRDraft  bool   `json:"pr_draft"`
		} `json:"pieces"`
	} `json:"projects"`
}

// mpPieceShow is `mp status --ensure-id --json` for one piece.
type mpPieceShow struct {
	InPiece      bool   `json:"in_piece"`
	ID           string `json:"id"`
	PieceName    string `json:"piece_name"`
	WorktreePath string `json:"worktree_path"`
	RepoRoot     string `json:"repo_root"`
}

// mpCreated is `mp create --json`.
type mpCreated struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	WorktreePath string `json:"worktree_path"`
	SessionName  string `json:"session_name"`
}
