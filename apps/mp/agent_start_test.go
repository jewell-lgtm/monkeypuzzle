package main

import "testing"

func TestCommandLine(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{`claude "fix it"`}, `claude "fix it"`},
		{[]string{"claude", "--model", "opus"}, "claude --model opus"},
		{[]string{"claude", "it's a prompt"}, `claude 'it'\''s a prompt'`},
		{[]string{"run", ""}, "run ''"},
		{[]string{"echo", "$HOME"}, "echo '$HOME'"},
	} {
		if got := commandLine(tc.args); got != tc.want {
			t.Errorf("commandLine(%q) = %q, want %q", tc.args, got, tc.want)
		}
	}
}
