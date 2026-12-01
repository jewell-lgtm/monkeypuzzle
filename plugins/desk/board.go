package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Row is one piece on the board: enough to know whether it needs the human,
// and nothing about how its work is going inside.
type Row struct {
	Topic       string    `json:"topic,omitempty"`
	Desk        string    `json:"desk,omitempty"`
	Project     string    `json:"project"`
	ProjectPath string    `json:"project_path"`
	Piece       string    `json:"piece"`
	PieceID     string    `json:"piece_id"`
	Host        string    `json:"host,omitempty"`
	State       string    `json:"state,omitempty"`
	Line        string    `json:"line,omitempty"`
	UpdatedAt   time.Time `json:"updated_at,omitzero"`
	Agent       string    `json:"agent,omitempty"`
	Pane        string    `json:"pane,omitempty"`
	PRNumber    int       `json:"pr_number,omitempty"`
	PRDraft     bool      `json:"pr_draft,omitempty"`
	NeedsYou    bool      `json:"needs_you"`
	Stale       string    `json:"stale,omitempty"`
	rank        int
}

// boardInput is everything the board is built from, already read from mp and
// the store.
type boardInput struct {
	List    mpListAll
	Agents  mpAgentList
	Go      mpGo
	Entries []Entry
	Topics  map[string]topicMember
	// Desk limits the board to that desk's pieces; "" means every piece mp
	// knows, with the desk's status where there is one.
	Desk string
}

// buildBoard joins mp's live view with the stored status lines. It also
// returns the entries whose piece mp no longer lists, so the caller can drop
// them; an entry is only dropped when its project listed cleanly.
func buildBoard(in boardInput) (rows []Row, gone []Entry) {
	type key struct{ project, piece string }
	agent := map[key]mpAgent{}
	for _, a := range in.Agents.Agents {
		k := key{a.Project, a.Piece}
		if cur, ok := agent[k]; !ok || severity(a.Status) > severity(cur.Status) {
			agent[k] = a
		}
	}
	type pr struct {
		number int
		draft  bool
	}
	prs := map[key]pr{}
	for _, p := range in.Go.Projects {
		for _, pc := range p.Pieces {
			if pc.PRNumber != 0 {
				prs[key{p.Name, pc.Name}] = pr{pc.PRNumber, pc.PRDraft}
			}
		}
	}
	entries := map[string]Entry{}
	for _, e := range in.Entries {
		entries[e.PieceID] = e
	}

	live := map[string]bool{}
	cleanProjects := map[string]bool{}
	for _, p := range in.List.Projects {
		if p.Error == "" {
			cleanProjects[filepath.Clean(p.Path)] = true
		}
		for _, pc := range p.Pieces {
			if pc.ID != "" {
				live[pc.ID] = true
			}
			e, onDesk := entries[pc.ID]
			if pc.ID == "" {
				onDesk = false
			}
			m, inTopic := in.Topics[pc.ID]
			if inTopic && (onDesk && e.Desk != m.Desk || m.Box != "") {
				inTopic = false
			}
			if in.Desk != "" && (!onDesk || e.Desk != in.Desk) && (!inTopic || m.Desk != in.Desk) {
				continue
			}
			k := key{p.Name, pc.Name}
			a := agent[k]
			r := Row{
				Project:     p.Name,
				ProjectPath: p.Path,
				Piece:       pc.Name,
				PieceID:     pc.ID,
				Host:        pc.Host,
				Agent:       a.Status,
				Pane:        a.Pane,
				PRNumber:    prs[k].number,
				PRDraft:     prs[k].draft,
			}
			if r.Agent == "" {
				r.Agent = pc.AgentStatus
			}
			if onDesk {
				r.Desk, r.State, r.Line, r.UpdatedAt = e.Desk, e.State, e.Line, e.UpdatedAt
			}
			if inTopic {
				r.Desk, r.Topic = m.Desk, m.Topic
			}
			r.rank, r.NeedsYou, r.Stale = classify(r.State, r.Agent, a.Status != "")
			rows = append(rows, r)
		}
	}
	for _, e := range in.Entries {
		if !live[e.PieceID] && cleanProjects[filepath.Clean(e.ProjectRoot)] {
			gone = append(gone, e)
		}
	}
	sortBoard(rows)
	return rows, gone
}

func sortBoard(rows []Row) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].rank != rows[j].rank {
			return rows[i].rank < rows[j].rank
		}
		if !rows[i].UpdatedAt.Equal(rows[j].UpdatedAt) {
			return rows[i].UpdatedAt.Before(rows[j].UpdatedAt)
		}
		return rows[i].Project+"/"+rows[i].Piece < rows[j].Project+"/"+rows[j].Piece
	})
}

func severity(status string) int {
	switch status {
	case "blocked":
		return 3
	case "working":
		return 2
	case "done":
		return 1
	}
	return 0
}

// classify places a piece on the board. A blocked agent (a permission dialog)
// needs the human whatever its status line says. A status line that
// contradicts what mp sees is flagged stale rather than trusted.
func classify(state, agent string, liveAgent bool) (rank int, needsYou bool, stale string) {
	switch {
	case agent == "blocked" || state == "waiting_on_human":
		rank, needsYou = 0, true
	case state == "blocked_on" || state == "held":
		rank = 1
	case state == "working" || agent == "working":
		rank = 2
	case state == "done":
		rank = 4
	default:
		rank = 3
	}
	switch {
	case state == "":
		stale = "no status"
	case state == "working" && !liveAgent:
		stale = "says working, no live agent"
	case state == "done" && agent == "working":
		stale = "says done, agent still working"
	case state == "waiting_on_human" && agent == "working":
		stale = "says waiting on you, agent working"
	}
	return rank, needsYou, stale
}

func readBoard(ctx context.Context, mp mpRunner, store *Store, desk string) ([]Row, error) {
	list, err := decode[mpListAll](mp(ctx, "", nil, "list", "--flat", "--all", "--json"))
	if err != nil {
		return nil, err
	}
	agents, err := decode[mpAgentList](mp(ctx, "", nil, "agent", "list", "--all", "--json"))
	if err != nil {
		return nil, err
	}
	goView, err := decode[mpGo](mp(ctx, "", nil, "go", "--json"))
	if err != nil {
		return nil, err
	}
	entries, err := store.List("")
	if err != nil {
		return nil, err
	}
	var entriesQuery string
	var args []any
	if desk != "" {
		entriesQuery = " WHERE desk=?"
		args = append(args, desk)
	}
	members, err := listTopicMembers(store.db, entriesQuery, args...)
	if err != nil {
		return nil, err
	}
	byID := map[string]topicMember{}
	for _, m := range members {
		byID[m.ID] = m
	}
	rows, gone := buildBoard(boardInput{List: list, Agents: agents, Go: goView, Entries: entries, Desk: desk, Topics: byID})
	if len(members) > 0 {
		rows = addRemoteTopicRows(ctx, rows, members)
	}
	for _, e := range gone {
		if err := store.Delete(e.PieceID); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

func printBoard(w io.Writer, rows []Row, now time.Time) {
	if len(rows) == 0 {
		_, _ = fmt.Fprintln(w, "Nothing on the desk.")
		return
	}
	for _, r := range rows {
		mark := "  "
		if r.NeedsYou {
			mark = "▶ "
		}
		var parts []string
		name := r.Project + "/" + r.Piece
		if r.Host != "" {
			name += "@" + r.Host
		}
		parts = append(parts, name)
		if r.Topic != "" {
			parts = append(parts, "["+r.Topic+"]")
		}
		if r.PRNumber != 0 {
			pr := fmt.Sprintf("#%d", r.PRNumber)
			if r.PRDraft {
				pr += " draft"
			}
			parts = append(parts, pr)
		}
		if r.State != "" {
			s := r.State
			if r.Line != "" {
				s += ": " + r.Line
			}
			s += " (" + age(now.Sub(r.UpdatedAt)) + ")"
			parts = append(parts, s)
		}
		if r.Agent != "" {
			parts = append(parts, "agent "+r.Agent)
		}
		if r.Stale != "" {
			parts = append(parts, "["+r.Stale+"]")
		}
		_, _ = fmt.Fprintln(w, mark+strings.Join(parts, "  "))
	}
}

func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// The existing board sees placement links, including links without piece IDs.
// Only a matching source reply can replace a link with a live topic row.
func addRemoteTopicRows(ctx context.Context, rows []Row, members []topicMember) []Row {
	byDesk := map[string][]topicMember{}
	for _, m := range members {
		if m.Box != "" {
			byDesk[m.Desk] = append(byDesk[m.Desk], m)
		}
	}
	if len(byDesk) == 0 {
		return rows
	}
	type key struct{ project, piece, box string }
	replacements := map[key]bool{}
	var remote []Row
	for desk, members := range byDesk {
		evidence := readMemberEvidence(ctx, desk, members, false)
		for _, m := range members {
			item := evidence[m.ID]
			switch item.Outcome {
			case "active":
				replacements[key{m.Project, item.Name, m.Box}] = true
			case "source unavailable", "desk status unavailable":
			default:
				continue
			}
			r := Row{
				Project: m.Project, ProjectPath: m.Root, Piece: item.Name, PieceID: m.ID,
				Topic: m.Topic, Desk: m.Desk, Host: m.Box, State: item.State, Line: item.Line,
				Agent: item.Agent, PRNumber: item.PRNumber, PRDraft: item.PRDraft,
			}
			if item.UpdatedAt != nil {
				r.UpdatedAt = *item.UpdatedAt
			}
			r.rank, r.NeedsYou, r.Stale = classify(r.State, r.Agent, r.Agent != "")
			if item.Outcome != "active" {
				r.Stale = item.Outcome
			}
			remote = append(remote, r)
		}
	}
	kept := rows[:0]
	for _, r := range rows {
		if !replacements[key{r.Project, r.Piece, r.Host}] {
			kept = append(kept, r)
		}
	}
	rows = append(kept, remote...)
	sortBoard(rows)
	return rows
}
