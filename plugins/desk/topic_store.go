package main

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const topicMigration = `
CREATE TABLE IF NOT EXISTS topics (
 desk TEXT NOT NULL, id TEXT NOT NULL, brief TEXT NOT NULL,
 plan TEXT NOT NULL DEFAULT '', refreshed INTEGER NOT NULL DEFAULT 0,
 revision INTEGER NOT NULL DEFAULT 0, stale INTEGER NOT NULL DEFAULT 0,
 reuse_plan INTEGER NOT NULL DEFAULT 1,
 PRIMARY KEY (desk, id)
);
CREATE TABLE IF NOT EXISTS topic_members (
 piece_id TEXT PRIMARY KEY, desk TEXT NOT NULL, topic TEXT NOT NULL,
 project TEXT NOT NULL, name TEXT NOT NULL, root TEXT NOT NULL, box TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS topic_members_topic ON topic_members(desk, topic);
`

type topicRecord struct {
	Desk        string     `json:"desk"`
	ID          string     `json:"id"`
	Brief       string     `json:"brief"`
	Plan        string     `json:"plan,omitempty"`
	RefreshedAt *time.Time `json:"refreshed_at,omitempty"`
	Stale       bool       `json:"stale"`
	Closed      bool       `json:"closed,omitempty"`
	revision    int64
	reusePlan   bool
}

type topicSource struct {
	Project, Root, Box string
}

type topicMember struct {
	topicSource
	ID, Name, Desk, Topic string
}

const topicColumns = "desk, id, brief, plan, refreshed, revision, stale, reuse_plan, closed"

func scanTopic(row scanner) (topicRecord, error) {
	var t topicRecord
	var refreshed int64
	err := row.Scan(&t.Desk, &t.ID, &t.Brief, &t.Plan, &refreshed, &t.revision, &t.Stale, &t.reusePlan, &t.Closed)
	if refreshed != 0 {
		at := time.UnixMilli(refreshed).UTC()
		t.RefreshedAt = &at
	}
	return t, err
}

func (s *Store) listTopics(desk string, closed bool) ([]topicRecord, error) {
	rows, err := s.db.Query("SELECT "+topicColumns+" FROM topics WHERE desk = ? AND closed = ? ORDER BY id", desk, closed)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []topicRecord{}
	for rows.Next() {
		t, err := scanTopic(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func changed(result sql.Result, err error, missing error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return missing
	}
	return nil
}

func missingTopic(id string) error { return fmt.Errorf("no topic %q on this desk", id) }

// Closing a topic changes its visibility. Its members and saved plan stay available.
func (s *Store) setTopicClosed(desk, id string, closed bool) error {
	result, err := s.db.Exec("UPDATE topics SET closed=? WHERE desk=? AND id=?", closed, desk, id)
	return changed(result, err, missingTopic(id))
}

func (s *Store) writeTopic(desk, id, brief string, edit bool) error {
	if edit {
		result, err := s.db.Exec("UPDATE topics SET brief=?, revision=revision+1, stale=(plan != '') WHERE desk=? AND id=?", brief, desk, id)
		return changed(result, err, missingTopic(id))
	}
	result, err := s.db.Exec("INSERT INTO topics(desk,id,brief) VALUES(?,?,?) ON CONFLICT DO NOTHING", desk, id, brief)
	return changed(result, err, fmt.Errorf("topic %q already exists on this desk", id))
}

const memberQuery = "SELECT piece_id, desk, topic, project, name, root, box FROM topic_members"

type topicQuerier interface {
	Query(string, ...any) (*sql.Rows, error)
}

func listTopicMembers(db topicQuerier, where string, args ...any) ([]topicMember, error) {
	rows, err := db.Query(memberQuery+where+" ORDER BY project, name, box, piece_id", args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []topicMember{}
	for rows.Next() {
		var m topicMember
		if err := rows.Scan(&m.ID, &m.Desk, &m.Topic, &m.Project, &m.Name, &m.Root, &m.Box); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) readTopic(desk, id string) (topicRecord, []topicMember, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return topicRecord{}, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	t, err := scanTopic(tx.QueryRow("SELECT "+topicColumns+" FROM topics WHERE desk=? AND id=?", desk, id))
	if errors.Is(err, sql.ErrNoRows) {
		err = missingTopic(id)
	}
	if err != nil {
		return t, nil, err
	}
	members, err := listTopicMembers(tx, " WHERE desk=? AND topic=?", desk, id)
	return t, members, err
}

func dirtyTopic(tx *sql.Tx, desk, id string, removal bool) error {
	result, err := tx.Exec("UPDATE topics SET revision=revision+1, stale=(plan != ''), reuse_plan=(reuse_plan AND NOT ?) WHERE desk=? AND id=?", removal, desk, id)
	return changed(result, err, missingTopic(id))
}

func (s *Store) addTopicMember(m topicMember, move bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Take the writer lock before checking ownership.
	if err := dirtyTopic(tx, m.Desk, m.Topic, false); err != nil {
		return err
	}
	var existingDesk, existingTopic string
	err = tx.QueryRow("SELECT desk, topic FROM topic_members WHERE piece_id=?", m.ID).Scan(&existingDesk, &existingTopic)
	switch {
	case err == nil && existingDesk != m.Desk:
		return fmt.Errorf("piece %s is assigned to desk %q", m.ID, existingDesk)
	case err == nil && existingTopic != m.Topic:
		if !move {
			return fmt.Errorf("piece %s belongs to topic %q (use --move)", m.ID, existingTopic)
		}
		if err := dirtyTopic(tx, existingDesk, existingTopic, true); err != nil {
			return err
		}
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if m.Box == "" {
		var desk string
		err := tx.QueryRow("SELECT desk FROM pieces WHERE piece_id=?", m.ID).Scan(&desk)
		if err == nil && desk != m.Desk {
			return fmt.Errorf("piece %s is on desk %q", m.ID, desk)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	_, err = tx.Exec(`INSERT INTO topic_members(piece_id,desk,topic,project,name,root,box)
 VALUES(?,?,?,?,?,?,?) ON CONFLICT(piece_id) DO UPDATE SET topic=excluded.topic, project=excluded.project,
 name=excluded.name, root=excluded.root, box=excluded.box`, m.ID, m.Desk, m.Topic, m.Project, m.Name, m.Root, m.Box)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) removeTopicMember(desk, id, piece string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := dirtyTopic(tx, desk, id, true); err != nil {
		return err
	}
	result, err := tx.Exec("DELETE FROM topic_members WHERE desk=? AND topic=? AND piece_id=?", desk, id, piece)
	if err := changed(result, err, fmt.Errorf("piece %q is not a member of topic %q", piece, id)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) saveTopicPlan(t topicRecord, plan string, at time.Time) error {
	result, err := s.db.Exec(`UPDATE topics SET plan=?, refreshed=?, stale=0, reuse_plan=1, revision=revision+1
 WHERE desk=? AND id=? AND revision=?`, plan, at.UnixMilli(), t.Desk, t.ID, t.revision)
	return changed(result, err, errors.New("topic changed during refresh; refresh it again"))
}
