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
	ack := func(desk string, ids ...string) []string {
		t.Helper()
		var result struct {
			Acknowledged []string `json:"acknowledged"`
		}
		if err := json.Unmarshal([]byte(must(desk, "", append([]string{"ack"}, ids...)...)), &result); err != nil {
			t.Fatal(err)
		}
		return result.Acknowledged
	}
	if len(ack("beta", id)) != 0 || len(poll("beta")) != 0 {
		t.Fatal("cross-desk access")
	}
	rows := poll("alpha")
	if len(rows) != 2 || rows[0] != first[0] || rows[1].Body != "second" {
		t.Fatal(rows)
	}
	if got := ack("alpha", id, "unknown"); len(got) != 1 || got[0] != id {
		t.Fatal(got)
	}
	if got := ack("alpha", id); len(got) != 0 {
		t.Fatal(got)
	}
	store, err := openDefaultStore()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	var count int
	if err := store.db.QueryRow("SELECT count(*) FROM inbox WHERE id=?", id).Scan(&count); err != nil || count != 0 {
		t.Fatalf("acknowledged row remains: %d (%v)", count, err)
	}
	if got := poll("alpha"); len(got) != 1 || got[0] != rows[1] {
		t.Fatal(got)
	}
	if _, err := run("alpha", "  ", "send"); err == nil {
		t.Fatal("accepted empty report")
	}
}
