package promptinput

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/jewell-lgtm/monkeypuzzle/pkg/styles"
)

type Mode int

const (
	Prompt Mode = iota
	File
	Markdown
)

type Model struct {
	Mode            Mode
	Input, Path     textinput.Model
	Editor          textarea.Model
	Value           string
	Cancelled, Done bool
	problem         string
}

func New() Model {
	ti := textinput.New()
	ti.Placeholder = "Describe the work…"
	ti.CharLimit = 200
	ti.Width = 60
	ti.Focus()
	path := textinput.New()
	path.Placeholder = "~/handovers/fix-login.md"
	path.Width = 60
	editor := textarea.New()
	editor.Placeholder = "# Fix login"
	editor.ShowLineNumbers = false
	editor.MaxHeight = 0
	editor.SetHeight(7)
	editor.SetWidth(64)
	return Model{Input: ti, Path: path, Editor: editor}
}

func (m Model) Init() tea.Cmd { return textinput.Blink }

func (m *Model) cycle(delta Mode) tea.Cmd {
	m.Input.Blur()
	m.Path.Blur()
	m.Editor.Blur()
	m.Mode = (m.Mode + delta + 3) % 3
	switch m.Mode {
	case File:
		return m.Path.Focus()
	case Markdown:
		return m.Editor.Focus()
	default:
		return m.Input.Focus()
	}
}

func (m *Model) submit() tea.Cmd {
	switch m.Mode {
	case File:
		path := strings.TrimSpace(m.Path.Value())
		if strings.HasPrefix(path, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				m.problem = err.Error()
				return nil
			}
			path = filepath.Join(home, path[2:])
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || path == "-" {
			m.problem = "Enter the path to a non-empty file."
			return nil
		}
		m.Value = path
	case Markdown:
		m.Value = m.Editor.Value()
	default:
		m.Value = m.Input.Value()
	}
	if strings.TrimSpace(m.Value) == "" {
		m.problem = "Enter some text first."
		return nil
	}
	m.Done = true
	return tea.Quit
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		width := max(12, min(72, msg.Width-6))
		m.Input.Width = width
		m.Path.Width = width
		m.Editor.SetWidth(width)
		m.Editor.SetHeight(max(3, min(12, msg.Height-8)))
	case tea.KeyMsg:
		m.problem = ""
		switch msg.String() {
		case "ctrl+c", "esc":
			m.Cancelled = true
			return m, tea.Quit
		case "tab", "shift+tab":
			delta := Mode(1)
			if msg.Type == tea.KeyShiftTab {
				delta = -1
			}
			cmd = m.cycle(delta)
			return m, cmd
		case "enter", "ctrl+s":
			if m.Mode != Markdown || msg.Type == tea.KeyCtrlS {
				cmd = m.submit()
				return m, cmd
			}
		}
	}
	switch m.Mode {
	case File:
		m.Path, cmd = m.Path.Update(msg)
	case Markdown:
		m.Editor, cmd = m.Editor.Update(msg)
	default:
		m.Input, cmd = m.Input.Update(msg)
	}
	return m, cmd
}

func (m Model) View() string {
	if m.Cancelled {
		return styles.Subtle.Render("Cancelled.\n")
	}
	if m.Done {
		return ""
	}
	labels := []string{"Prompt", "Handover file", "Markdown"}
	labels[m.Mode] = styles.Title.Render("[" + labels[m.Mode] + "]")
	view, help := m.Input.View(), "enter create"
	switch m.Mode {
	case File:
		view = m.Path.View()
	case Markdown:
		view, help = m.Editor.View(), "enter newline • ctrl+s create"
	}
	if m.problem != "" {
		view += "\n" + m.problem
	}
	return fmt.Sprintf("%s\n\n%s\n\n%s", strings.Join(labels, "  "), view, styles.Subtle.Render("tab change mode • "+help+" • esc cancel"))
}
