package adapters

import (
	"context"
	"slices"
	"testing"

	"github.com/jewell-lgtm/monkeypuzzle/internal/core"
)

func TestListSessions(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name  string
		setup func(*MockExec)
		mux   func(*MockExec) core.SessionLister
		want  []string
	}{
		{
			name: "herdr",
			setup: func(e *MockExec) {
				e.AddResponse("herdr", []string{"workspace", "list"}, herdrListJSON(
					`{"workspace_id":"w1","label":"mp/proj/a"}`,
					`{"workspace_id":"w2","label":"mp/proj/b"}`,
				), nil)
			},
			mux:  func(e *MockExec) core.SessionLister { return NewHerdrMultiplexer(e) },
			want: []string{"mp/proj/a", "mp/proj/b"},
		},
		{
			name: "cmux skips untitled workspaces",
			setup: func(e *MockExec) {
				e.AddResponse("cmux", []string{"workspace", "list", "--json"},
					[]byte(`{"workspaces":[{"ref":"workspace:1","custom_title":"mp/proj/a"},{"ref":"workspace:2","custom_title":null}]}`), nil)
			},
			mux:  func(e *MockExec) core.SessionLister { return NewCmuxMultiplexer(e) },
			want: []string{"mp/proj/a"},
		},
		{
			name: "tmux",
			setup: func(e *MockExec) {
				e.AddResponse("tmux", []string{"list-sessions", "-F", "#{session_name}"}, []byte("mp/proj/a\nmp/proj/b\n"), nil)
			},
			mux:  func(e *MockExec) core.SessionLister { return NewTmuxMultiplexer(e) },
			want: []string{"mp/proj/a", "mp/proj/b"},
		},
		{
			name: "zellij",
			setup: func(e *MockExec) {
				e.AddResponse("zellij", []string{"action", "query-tab-names"}, []byte("mp/proj/a\n  mp/proj/b \n\n"), nil)
			},
			mux:  func(e *MockExec) core.SessionLister { return NewZellijMultiplexer(e) },
			want: []string{"mp/proj/a", "mp/proj/b"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exec := NewMockExec()
			tt.setup(exec)
			got, err := tt.mux(exec).ListSessions(ctx)
			if err != nil {
				t.Fatalf("ListSessions: %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("ListSessions = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSessionSet_ListsOnceForManyChecks(t *testing.T) {
	exec := NewMockExec()
	exec.AddResponse("herdr", []string{"workspace", "list"}, herdrListJSON(
		`{"workspace_id":"w1","label":"mp/proj/a"}`,
	), nil)

	live := core.SessionSet(context.Background(), NewHerdrMultiplexer(exec))
	for range 50 {
		if live("mp/proj/b") {
			t.Fatal("mp/proj/b reported live")
		}
	}
	if !live("mp/proj/a") {
		t.Error("mp/proj/a reported absent")
	}
	if n := len(exec.GetCalls()); n != 1 {
		t.Errorf("herdr called %d times, want 1", n)
	}
}

func TestSessionSet_ListFailureMeansNoSessions(t *testing.T) {
	exec := NewMockExec()
	exec.AddResponse("herdr", []string{"workspace", "list"}, nil, MockError("no socket"))

	live := core.SessionSet(context.Background(), NewHerdrMultiplexer(exec))
	if live("mp/proj/a") {
		t.Error("session reported live after a failed list")
	}
}

func TestSessionSet_FallsBackToExists(t *testing.T) {
	live := core.SessionSet(context.Background(), NewNoopMultiplexer())
	if live("anything") {
		t.Error("noop multiplexer reported a session")
	}
}
