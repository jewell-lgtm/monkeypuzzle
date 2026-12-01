package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTopicPlanRejectsStaleRefreshAndExcludesRemovedMemberPlan(t *testing.T) {
	store, err := openStore(filepath.Join(t.TempDir(), "desk.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if err := store.writeTopic("team", "delivery", "ecosystem change", false); err != nil {
		t.Fatal(err)
	}
	if err := store.writeTopic("team", "other", "another outcome", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.readTopic("personal", "delivery"); err == nil {
		t.Fatal("cross-desk read succeeded")
	}
	member := topicMember{ID: "piece-id", Desk: "team", Topic: "delivery", Name: "component"}
	if err := store.addTopicMember(member, false); err != nil {
		t.Fatal(err)
	}
	draft, _, err := store.readTopic("team", "delivery")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1000, 0).UTC()
	if err := store.saveTopicPlan(draft, "initial plan", at); err != nil {
		t.Fatal(err)
	}
	inFlight, _, err := store.readTopic("team", "delivery")
	if err != nil {
		t.Fatal(err)
	}
	member.Topic = "other"
	if err := store.addTopicMember(member, false); err == nil || !strings.Contains(err.Error(), "--move") {
		t.Fatalf("unexpected move result %v", err)
	}
	if err := store.addTopicMember(member, true); err != nil {
		t.Fatal(err)
	}
	if err := store.saveTopicPlan(inFlight, "plan based on old membership", at); err == nil {
		t.Fatal("concurrent membership change should prevent saving")
	}
	changed, members, err := store.readTopic("team", "delivery")
	if err != nil || changed.Plan != "initial plan" || !changed.Stale || changed.reusePlan || len(members) != 0 {
		t.Fatalf("old topic: %+v, members %+v, err %v", changed, members, err)
	}
	_, members, err = store.readTopic("team", "other")
	if err != nil || len(members) != 1 || members[0].ID != member.ID {
		t.Fatalf("new topic: %+v, %v", members, err)
	}
}
