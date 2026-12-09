package ai

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

const ClientSessionSchema = `CREATE TABLE IF NOT EXISTS ai_client_sessions (
 id CHAR(24) PRIMARY KEY,user_id CHAR(24) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 note_id CHAR(24) NOT NULL,title TEXT NOT NULL,snapshot JSONB NOT NULL,
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
 CREATE INDEX IF NOT EXISTS idx_ai_client_sessions_user ON ai_client_sessions(user_id,updated_at DESC);`

var ErrClientSession = errors.New("aiInvalidClientSession")

type ClientSession struct {
	ID        string          `json:"id"`
	NoteID    string          `json:"noteId"`
	NoteTitle string          `json:"noteTitle,omitempty"`
	Title     string          `json:"title"`
	Snapshot  json.RawMessage `json:"snapshot"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

func (s Tasks) ClientSessions(ctx context.Context, owner string) ([]ClientSession, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT s.id,s.note_id,COALESCE(n.title,''),s.title,s.snapshot,s.updated_at
		FROM ai_client_sessions s LEFT JOIN notes n ON n.id=s.note_id AND n.user_id=s.user_id AND NOT n.is_deleted AND NOT n.is_trash
		WHERE s.user_id=$1 ORDER BY s.updated_at DESC LIMIT 30`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ClientSession{}
	for rows.Next() {
		var item ClientSession
		if err := rows.Scan(&item.ID, &item.NoteID, &item.NoteTitle, &item.Title, &item.Snapshot, &item.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
func (s Tasks) SaveClientSession(ctx context.Context, owner string, item ClientSession) error {
	if !validIDs(owner) || !validIDs(item.ID) || item.NoteID != "" && !validIDs(item.NoteID) || item.Title == "" || len(item.Title) > 200 || len(item.Snapshot) > 8*1024*1024 {
		return ErrClientSession
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO ai_client_sessions(id,user_id,note_id,title,snapshot,updated_at) VALUES($1,$2,$3,$4,$5,now()) ON CONFLICT(id) DO UPDATE SET note_id=EXCLUDED.note_id,title=EXCLUDED.title,snapshot=EXCLUDED.snapshot,updated_at=now() WHERE ai_client_sessions.user_id=$2`, item.ID, owner, item.NoteID, item.Title, item.Snapshot)
	return err
}
func (s Tasks) DeleteClientSession(ctx context.Context, owner, id string) error {
	if !validIDs(owner) || !validIDs(id) {
		return ErrClientSession
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM ai_client_sessions WHERE id=$1 AND user_id=$2`, id, owner)
	return err
}
