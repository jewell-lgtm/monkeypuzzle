package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/jewell-lgtm/monkeypuzzle/pkg/cli"
)

// Keep topic order by first appearance in the urgency-sorted board. Agent
// consumers still get the original flat order from board --json.
type boardGroup struct{ desk, topic string }
type boardUI struct {
	rows                           []Row
	cursor, width, height, waiting int
	open, refresh                  bool
}

func newBoardUI(rows []Row) boardUI {
	m := boardUI{width: 80, height: 24}
	var order []boardGroup
	groups := map[boardGroup][]Row{}
	for _, r := range rows {
		k := boardGroup{r.Desk, r.Topic}
		if len(groups[k]) == 0 {
			order = append(order, k)
		}
		groups[k] = append(groups[k], r)
		if r.NeedsYou {
			m.waiting++
		}
	}
	for _, k := range order {
		m.rows = append(m.rows, groups[k]...)
	}
	return m
}

func (m boardUI) Init() tea.Cmd { return nil }
func (m boardUI) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch t := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = t.Width, t.Height
	case tea.KeyMsg:
		switch t.String() {
		case "up", "k":
			m.cursor = max(0, m.cursor-1)
		case "down", "j":
			m.cursor = min(len(m.rows)-1, m.cursor+1)
		case "home":
			m.cursor = 0
		case "end":
			m.cursor = len(m.rows) - 1
		case "r":
			m.refresh = true
			return m, tea.Quit
		case "q", "esc", "ctrl+c":
			return m, tea.Quit
		case "enter":
			r := m.rows[m.cursor]
			if r.PieceID != "" && r.Host == "" {
				m.open = true
				return m, tea.Quit
			}
		}
	}
	return m, nil
}

func boardText(s string) string {
	return strings.Join(strings.FieldsFunc(ansi.Strip(s), func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }), " ")
}

func rowStatus(r Row) string {
	switch {
	case r.NeedsYou:
		return "needs you"
	case r.State == "blocked_on":
		return "waiting"
	case r.State != "":
		return r.State
	case r.Agent != "":
		return r.Agent
	default:
		return "no status"
	}
}

func (m boardUI) View() string {
	if len(m.rows) == 0 {
		return "Nothing on the desk."
	}
	w := max(1, m.width-1)
	if m.height < 7 || w < 20 {
		return ansi.Truncate("Resize terminal · q quit", w, "")
	}
	noun, verb := "pieces", "need"
	if len(m.rows) == 1 {
		noun = "piece"
	}
	if m.waiting == 1 {
		verb = "needs"
	}
	heading := fmt.Sprintf("Desk   %d %s · %d %s you", len(m.rows), noun, m.waiting, verb)
	accent := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("114"))
	detail := m.rows[m.cursor]
	title := detail.Project + "/" + detail.Piece
	if detail.Host != "" {
		title += " @" + detail.Host
	}
	info := []string{boardText(title), rowStatus(detail)}
	if detail.Stale != "" {
		info = append(info, "Check status: "+detail.Stale)
	}
	if detail.Line != "" {
		info = append(info, boardText(detail.Line))
	}
	if detail.Host != "" {
		info = append(info, "Connect to "+boardText(detail.Host)+" to open")
	}
	if detail.PRNumber != 0 {
		info = append(info, fmt.Sprintf("#%d", detail.PRNumber))
	}
	wide := w >= 80
	left, right := w, w
	height := m.height - 4
	if wide {
		left = w / 2
		right = w - left - 3
	} else {
		height = max(1, height/2)
	}
	var lines []string
	selected := 0
	for i, r := range m.rows {
		if i == 0 || m.rows[i-1].Topic != r.Topic || m.rows[i-1].Desk != r.Desk {
			name := r.Topic
			if name == "" {
				name = "Other pieces"
			}
			if r.Desk != "" {
				name = r.Desk + " / " + name
			}
			lines = append(lines, accent.Render(ansi.Truncate("◆ "+boardText(name), left, "…")))
		}
		prefix := "  "
		if i == m.cursor {
			prefix = "› "
			selected = len(lines)
		}
		label := rowStatus(r)
		name := ansi.Truncate(boardText(r.Piece), max(1, left-len(label)-4), "…")
		line := prefix + name + strings.Repeat(" ", max(1, left-2-lipgloss.Width(name)-len(label))) + label
		if i == m.cursor {
			line = lipgloss.NewStyle().Reverse(true).Render(line)
		}
		lines = append(lines, line)
	}
	start := max(0, min(selected-height/2, len(lines)-height))
	list := strings.Join(lines[start:min(len(lines), start+height)], "\n")
	text := strings.Split(ansi.Wrap(strings.Join(info, "\n"), right, ""), "\n")
	panel := strings.Join(text[:min(height, len(text))], "\n")
	body := list + "\n\n" + panel
	if wide {
		body = lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(left).Render(list), "   ", panel)
	}
	hint := "↑↓ select · enter open · r refresh · q quit"
	if w < 44 {
		hint = "↑↓ · ↵ open · r refresh · q"
	}
	return accent.Render(ansi.Truncate(heading, w, "…")) + "\n\n" + body + "\n" + ansi.Truncate(hint, w, "…")
}

func showBoard(ctx context.Context, store *Store, desk string, rows []Row, plain bool) error {
	if plain || !cli.IsInteractive() || os.Getenv("TERM") == "dumb" {
		printBoard(os.Stdout, rows, now())
		return nil
	}
	selected := ""
	for len(rows) > 0 {
		m := newBoardUI(rows)
		for i, r := range m.rows {
			if selected != "" && r.PieceID == selected {
				m.cursor = i
				break
			}
		}
		result, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithAltScreen()).Run()
		if err != nil {
			return err
		}
		m = result.(boardUI)
		selected = m.rows[m.cursor].PieceID
		if m.open {
			return runGo(ctx, selected)
		}
		if !m.refresh {
			return nil
		}
		rows, err = readBoard(ctx, mp, store, desk)
		if err != nil {
			return err
		}
	}
	fmt.Println("Nothing on the desk.")
	return nil
}
