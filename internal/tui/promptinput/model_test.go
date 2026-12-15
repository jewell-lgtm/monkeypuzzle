package promptinput

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func keys(m Model, events ...tea.KeyMsg) Model {
	for _, event := range events {
		next, _ := m.Update(event)
		m = next.(Model)
	}
	return m
}

func TestCreateInputs(t *testing.T) {
	tab := tea.KeyMsg{Type: tea.KeyTab}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	save := tea.KeyMsg{Type: tea.KeyCtrlS}
	paste := func(text string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text), Paste: true} }
	t.Run("prompt remains default", func(t *testing.T) {
		m := keys(New(), paste("Fix login"), enter)
		if !m.Done || m.Mode != Prompt || m.Value != "Fix login" {
			t.Fatal(m.View())
		}
	})
	t.Run("file validation and home expansion", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		path := filepath.Join(home, "my brief.md")
		m := keys(New(), tab, paste("~/my brief.md"), enter)
		if m.Done || m.problem == "" {
			t.Fatal("accepted missing handover")
		}
		if err := os.WriteFile(path, []byte("# Test"), 0600); err != nil {
			t.Fatal(err)
		}
		m = keys(m, enter)
		if !m.Done || m.Mode != File || m.Value != path {
			t.Fatal(m.View())
		}
	})
	t.Run("multiline markdown survives mode changes", func(t *testing.T) {
		body := strings.Repeat("a long line of notes\n", 120) + "last line"
		m := keys(New(), tab, tab, paste("# Title"), enter, paste(body))
		if m.Done {
			t.Fatal("enter submitted Markdown")
		}
		m = keys(m, tab, tea.KeyMsg{Type: tea.KeyShiftTab}, save)
		if !m.Done || m.Mode != Markdown || m.Value != "# Title\n"+body {
			t.Fatalf("unexpected Markdown: %q", m.Value)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		m := keys(New(), tab, tab, save, tea.KeyMsg{Type: tea.KeyEsc})
		if !m.Cancelled || m.Done {
			t.Fatal("expected cancellation")
		}
	})
}
