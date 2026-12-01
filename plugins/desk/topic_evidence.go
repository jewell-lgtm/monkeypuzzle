package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jewell-lgtm/monkeypuzzle/internal/adapters"
	"github.com/jewell-lgtm/monkeypuzzle/internal/core/history"
	piececmd "github.com/jewell-lgtm/monkeypuzzle/internal/core/piece"
	"github.com/jewell-lgtm/monkeypuzzle/internal/registry"
)

const topicReadTimeout = 12 * time.Second
const topicLogLines = 10

type topicEvent struct {
	Event string `json:"event"`
	At    string `json:"at"`
}

type topicEvidence struct {
	ID        string       `json:"piece_id"`
	Project   string       `json:"project,omitempty"`
	Name      string       `json:"piece,omitempty"`
	Box       string       `json:"box,omitempty"`
	Outcome   string       `json:"outcome"`
	State     string       `json:"status,omitempty"`
	Line      string       `json:"status_line,omitempty"`
	UpdatedAt *time.Time   `json:"updated_at,omitempty"`
	Agent     string       `json:"agent,omitempty"`
	Parent    string       `json:"parent,omitempty"`
	PRNumber  int          `json:"pr_number,omitempty"`
	PRDraft   bool         `json:"pr_draft,omitempty"`
	Issues    []string     `json:"issues,omitempty"`
	Logs      []string     `json:"log,omitempty"`
	Events    []topicEvent `json:"events,omitempty"`
}

func limitText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' {
			return ' '
		}
		return r
	}, s)
	// Round down to a character boundary if truncated.
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xc0 == 0x80 {
		n--
	}
	return s[:n] + "…"
}

func (src topicSource) run(ctx context.Context, args ...string) ([]byte, error) {
	// MP_HOST inherited from an outer plugin invocation must never reroute a local read.
	env := []string{"MP_HOST=", "MP_DIR="}
	if src.Box != "" {
		return mp(ctx, "", env, append([]string{"--host", src.Box, "--dir", src.Root}, args...)...)
	}
	return mp(ctx, src.Root, env, args...)
}

func (src topicSource) localPieces(ctx context.Context) ([]mpPiece, error) {
	return decode[[]mpPiece](src.run(ctx, "list", "--flat", "--json"))
}

func resolveTopicMember(ctx context.Context, desk, id, selector, box string) (topicMember, error) {
	project, name, qualified := strings.Cut(selector, "/")
	reg, err := registry.Load()
	if err != nil {
		return topicMember{}, err
	}
	var matches []topicMember
	var readFailed bool
	for _, p := range reg.Projects {
		if p.Hidden || qualified && p.Name != project || box != "" && p.Host != "" && p.Host != box {
			continue
		}
		if !qualified && box == "" && p.Host != "" {
			continue
		}
		src := topicSource{Project: p.Name, Root: p.Path, Box: p.Host}
		if qualified && src.Box == "" {
			placements, err := piececmd.ReadPlacements(p.Path, adapters.NewOSFS(""))
			if err != nil {
				return topicMember{}, err
			}
			if placement, ok := placements[name]; ok {
				if box != "" && box != placement.Box {
					continue
				}
				if placement.Pending || placement.RemoteProject == "" {
					return topicMember{}, fmt.Errorf("placement for %s is pending", selector)
				}
				src.Root, src.Box = placement.RemoteProject, placement.Box
			}
		}
		if box != "" && src.Box != box {
			continue
		}
		readCtx, cancel := context.WithTimeout(ctx, topicReadTimeout)
		rows, err := src.localPieces(readCtx)
		cancel()
		if err != nil {
			readFailed = true
			continue
		}
		for _, row := range rows {
			if row.Host != "" || !(qualified && row.Name == name || !qualified && row.ID == selector) {
				continue
			}
			member := topicMember{topicSource: src, ID: row.ID, Name: row.Name, Desk: desk, Topic: id}
			duplicate := false
			for _, match := range matches {
				if match.ID == member.ID && match.Root == member.Root && match.Box == member.Box {
					duplicate = true
					break
				}
			}
			if !duplicate {
				matches = append(matches, member)
			}
		}
	}
	if len(matches) == 0 {
		if readFailed {
			return topicMember{}, fmt.Errorf("could not resolve %q because a project was unavailable", selector)
		}
		return topicMember{}, fmt.Errorf("no piece %q; use project/piece for a piece on another host", selector)
	}
	if len(matches) > 1 {
		return topicMember{}, fmt.Errorf("piece selector %q is ambiguous; use its id or --box", selector)
	}
	member := matches[0]
	if member.ID == "" {
		return member, fmt.Errorf("piece %q has no id; run mp piece show --ensure-id in its worktree first", selector)
	}
	evidence := readMemberEvidence(ctx, desk, []topicMember{member}, false)[member.ID]
	if evidence.Outcome != "active" {
		return member, fmt.Errorf("cannot attach %q: %s", selector, evidence.Outcome)
	}
	return member, nil
}

func openEvidenceStore() (*Store, error) {
	dir, err := stateDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "desk.sqlite3")
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

// evidenceAtSource runs only on the machine that owns the worktrees. It reads
// one project and returns evidence for explicitly requested IDs.
func evidenceAtSource(ctx context.Context, desk string, ids []string, logs bool) (map[string]topicEvidence, error) {
	rows, err := (topicSource{}).localPieces(ctx)
	if err != nil {
		return nil, err
	}
	agents, _ := decode[mpAgentList](mp(ctx, "", []string{"MP_HOST=", "MP_DIR="}, "agent", "list", "--json"))
	agentStatus := map[string]string{}
	for _, agent := range agents.Agents {
		if severity(agent.Status) > severity(agentStatus[agent.Piece]) {
			agentStatus[agent.Piece] = agent.Status
		}
	}
	live := map[string]mpPiece{}
	for _, row := range rows {
		if row.ID != "" && row.Host == "" {
			if status := agentStatus[row.Name]; status != "" {
				row.AgentStatus = status
			}
			live[row.ID] = row
		}
	}
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	store, storeErr := openEvidenceStore()
	if store != nil {
		defer func() { _ = store.Close() }()
	}
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	events, historyErr := history.Read(history.ReadOptions{PieceIDs: wanted})
	out := map[string]topicEvidence{}
	for _, id := range ids {
		out[id] = topicEvidence{ID: id, Outcome: "unknown"}
	}
	for _, event := range events {
		evidence := out[event.PieceID]
		switch event.Event {
		case "piece.abandoned":
			evidence.Outcome = "abandoned"
		case "piece.merged", "piece.cleaned":
			evidence.Outcome = "merged"
		case "piece.done":
			forced, _ := event.Data["forced"].(bool)
			if !forced {
				evidence.Outcome = "merged"
			} else if evidence.Outcome != "merged" {
				evidence.Outcome = "closed"
			}
		case "pr.created", "pr.ready":
			if n, ok := event.Data["pr_number"].(float64); ok {
				evidence.PRNumber = int(n)
			}
			evidence.PRDraft = event.Event == "pr.created"
		case "piece.created", "piece.updated":
		default:
			continue
		}
		evidence.Events = append(evidence.Events, topicEvent{Event: event.Event, At: event.TS})
		if len(evidence.Events) > 10 {
			evidence.Events = evidence.Events[1:]
		}
		out[event.PieceID] = evidence
	}
	for _, id := range ids {
		evidence := out[id]
		var entry Entry
		err := storeErr
		if store != nil {
			entry, err = store.Get(id)
		}
		if err == nil && entry.Desk != desk {
			out[id] = topicEvidence{ID: id, Outcome: "on another desk"}
			continue
		}
		if err != nil && !errors.Is(err, errNotFound) && !errors.Is(err, os.ErrNotExist) {
			out[id] = topicEvidence{ID: id, Outcome: "desk status unavailable"}
			continue
		}
		if historyErr != nil {
			evidence.Issues = append(evidence.Issues, "lifecycle history unavailable")
		}
		row, ok := live[id]
		if ok {
			evidence.Outcome, evidence.Name, evidence.Parent, evidence.Agent = "active", row.Name, row.Parent, row.AgentStatus
			if pr, err := piececmd.ReadPRMetadata(row.WorktreePath, adapters.NewOSFS("")); err == nil {
				evidence.PRNumber, evidence.PRDraft = pr.PRNumber, pr.Draft
			}
		}
		if entry.PieceID != "" {
			evidence.State, evidence.Line = entry.State, limitText(entry.Line, 1024)
			if entry.State != "" {
				evidence.UpdatedAt = &entry.UpdatedAt
			}
		}
		if ok {
			_, _, stale := classify(evidence.State, evidence.Agent, evidence.Agent != "")
			if stale != "" {
				evidence.Issues = append(evidence.Issues, stale)
			}
		}
		if logs {
			readTopicLogs(ctx, cfg.Desks[desk], store, entry, row, &evidence)
		}
		out[id] = evidence
	}
	return out, nil
}

type limitedLog struct{ buf bytes.Buffer }

func (b *limitedLog) Write(p []byte) (int, error) {
	if len(p) > 256*1024-b.buf.Len() {
		return 0, errors.New("work log reader output exceeds limit")
	}
	return b.buf.Write(p)
}

func readTopicLogs(ctx context.Context, cfg DeskConfig, store *Store, entry Entry, row mpPiece, evidence *topicEvidence) {
	if len(cfg.Log.Show) > 0 && row.WorktreePath != "" {
		var log limitedLog
		vars := logVars(entry, mpPieceShow{WorktreePath: row.WorktreePath})
		// These placeholders can locate a log. The reader does not need the piece's prompt.
		vars.prompt = ""
		vars.desk, vars.piece, vars.pieceID = entry.Desk, row.Name, row.ID
		if _, err := runDeskCommand(ctx, cfg.Log.Show, vars, nil, "", &log, nil); err != nil {
			evidence.Issues = append(evidence.Issues, "configured work log unavailable")
			return
		}
		lines := strings.Split(strings.TrimSpace(log.buf.String()), "\n")
		for _, line := range lines[max(0, len(lines)-topicLogLines):] {
			if line = strings.TrimSpace(line); line != "" {
				evidence.Logs = append(evidence.Logs, limitText(line, 1024))
			}
		}
	} else if len(cfg.Log.Add) > 0 || len(cfg.Log.Show) > 0 {
		evidence.Issues = append(evidence.Issues, "configured work log unavailable")
	} else if store != nil && entry.PieceID != "" {
		logs, err := store.Log(entry.PieceID, topicLogLines)
		if err != nil {
			evidence.Issues = append(evidence.Issues, "work log unavailable")
			return
		}
		for _, line := range logs {
			evidence.Logs = append(evidence.Logs, line.At.UTC().Format(time.RFC3339)+" "+limitText(line.Text, 1024))
		}
	}
}

func readMemberEvidence(ctx context.Context, desk string, members []topicMember, logs bool) map[string]topicEvidence {
	ctx, cancel := context.WithTimeout(ctx, 2*topicReadTimeout)
	defer cancel()
	groups := map[topicSource][]topicMember{}
	result := make(map[string]topicEvidence, len(members))
	for _, m := range members {
		groups[m.topicSource] = append(groups[m.topicSource], m)
		result[m.ID] = topicEvidence{ID: m.ID, Project: m.Project, Name: m.Name, Box: m.Box, Outcome: "source unavailable"}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for src, members := range groups {
		wg.Go(func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			readCtx, cancel := context.WithTimeout(ctx, topicReadTimeout)
			defer cancel()
			args := []string{"desk", "--desk", desk, "topic", "evidence"}
			if logs {
				args = append(args, "--logs")
			}
			args = append(args, "--")
			for _, m := range members {
				args = append(args, m.ID)
			}
			evidence, err := decode[map[string]topicEvidence](src.run(readCtx, args...))
			mu.Lock()
			defer mu.Unlock()
			for _, m := range members {
				item := evidence[m.ID]
				if err != nil || item.ID != m.ID {
					item = topicEvidence{ID: m.ID, Outcome: "source unavailable"}
				}
				if item.Name == "" {
					item.Name = m.Name
				}
				item.Project, item.Box = m.Project, m.Box
				result[m.ID] = item
			}
		})
	}
	wg.Wait()
	return result
}
