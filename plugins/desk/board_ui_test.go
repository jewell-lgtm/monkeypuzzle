package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestBoardNavigation(t *testing.T) {
	rows := []Row{
		{Desk: "work", Topic: "orders", PieceID: "one", Piece: "checkout", NeedsYou: true, Line: "Keep guest items?"},
		{Desk: "work", Topic: "login", PieceID: "two", Piece: "fix-login", State: "working"},
		{Desk: "work", Topic: "orders", PieceID: "three", Piece: "invoice", Host: "box", State: "blocked_on", Line: "\x1b[31mWaiting for checkout\x1b[0m"},
	}
	m := newBoardUI(rows)
	if m.waiting != 1 || m.rows[1].PieceID != "three" || rows[1].PieceID != "two" {
		t.Fatal("group order changed source or lost an entry")
	}
	for _, width := range []int{32, 80, 120} {
		m.width = width
		view := m.View()
		if !strings.Contains(view, "Keep guest items?") {
			t.Fatalf("missing closure: %s", view)
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("overflow %d: %q", width, line)
			}
		}
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(boardUI)
	if !strings.Contains(m.View(), "Waiting for checkout") || strings.Contains(m.View(), "\x1b[31m") {
		t.Fatal("unsafe or missing closure")
	}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil {
		t.Fatal("remote focus")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	next, cmd := next.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil || !next.(boardUI).open || next.(boardUI).rows[next.(boardUI).cursor].PieceID != "two" {
		t.Fatal("wrong piece selected")
	}
}
