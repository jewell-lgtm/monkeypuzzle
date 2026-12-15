package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestInbox(t *testing.T) {
	isolate(t)
	run := func(desk, input string, args ...string) (string, error) {
		t.Helper()
		t.Setenv("MP_DESK", desk)
		cmd := inboxCmd()
		cmd.SetArgs(args)
		cmd.SetIn(strings.NewReader(input))
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		err := cmd.Execute()
		return out.String(), err
	}
	must := func(desk, input string, args ...string) string {
		t.Helper()
		out, err := run(desk, input, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	poll := func(desk string) []report {
		t.Helper()
		var rows []report
		if err := json.Unmarshal([]byte(must(desk, "", "poll")), &rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	const body = "first\n$HOME 'quoted'\n"
	receipt := must("alpha", body, "send", "--from", "worker")
	first := poll("alpha")
	if len(first) != 1 || first[0].Sender != "worker" || first[0].Body != body || first[0].ID == "" || !strings.Contains(receipt, first[0].ID) {
		t.Fatal(first)
	}
	id := first[0].ID
	must("alpha", "", "send", "second")
	if _, err := run("beta", "", "ack", id); err == nil || len(poll("beta")) != 0 {
		t.Fatal("cross-desk access")
	}
	if _, err := run("alpha", "", "ack", id, "unknown"); err == nil {
		t.Fatal("accepted unknown ID")
	}
	rows := poll("alpha")
	if len(rows) != 2 || rows[0] != first[0] || rows[1].Body != "second" {
		t.Fatal(rows)
	}
	must("alpha", "", "ack", id)
	must("alpha", "", "ack", id)
	if got := poll("alpha"); len(got) != 1 || got[0] != rows[1] {
		t.Fatal(got)
	}
	if _, err := run("alpha", "  ", "send"); err == nil {
		t.Fatal("accepted empty report")
	}
}
