package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// A handoff is explicit, user-authored neutral context. It never copies native
// provider state, keys, tools or an old model's pending write proposal.
const HandoffSchema = `CREATE TABLE IF NOT EXISTS ai_session_handoffs (
 session_id CHAR(24) PRIMARY KEY REFERENCES ai_sessions(id) ON DELETE CASCADE,
 source_session_id CHAR(24) NOT NULL,request_id CHAR(24) NOT NULL,request_digest TEXT NOT NULL,
 summary TEXT NOT NULL,include_content BOOLEAN NOT NULL,
 UNIQUE(source_session_id,request_id));
CREATE TABLE IF NOT EXISTS ai_handoff_references (
 session_id CHAR(24) NOT NULL REFERENCES ai_sessions(id) ON DELETE CASCADE,
 note_id CHAR(24) NOT NULL,usn INTEGER NOT NULL,PRIMARY KEY(session_id,note_id));`

type HandoffRequest struct {
	SourceSessionID string `json:"sourceSessionId"`
	Digest          string `json:"digest"`
	Text            string `json:"text"`
	RequestID       string `json:"requestId"`
}
type HandoffInfo struct {
	SourceSessionID string `json:"sourceSessionId"`
	Text            string `json:"text"`
	IncludeContent  bool   `json:"includeContent"`
}
type HandoffReference struct {
	NoteID string `json:"noteId"`
	USN    int    `json:"usn"`
}
type HandoffDraft struct {
	SourceSessionID string             `json:"sourceSessionId"`
	NoteID          string             `json:"noteId"`
	USN             int                `json:"usn"`
	Scope           Scope              `json:"scope"`
	IncludeContent  bool               `json:"includeContent"`
	Messages        []ChatMessage      `json:"messages"`
	PreviousSummary string             `json:"previousSummary"`
	References      []HandoffReference `json:"references"`
	Digest          string             `json:"digest"`
}

func validHandoff(p *HandoffRequest) bool {
	return p != nil && validIDs(p.SourceSessionID, p.RequestID) && len(p.Digest) == 64 && isLowerHex(p.Digest) && strings.TrimSpace(p.Text) != "" && utf8.ValidString(p.Text) && utf8.RuneCountInString(p.Text) <= 8000 && !strings.ContainsRune(p.Text, 0)
}
func isLowerHex(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
func (s Tasks) HandoffDraft(ctx context.Context, owner, sessionID string) (HandoffDraft, error) {
	if !validIDs(owner, sessionID) {
		return HandoffDraft{}, ErrTask
	}
	tx, err := taskTx(ctx, s.DB, owner)
	if err != nil {
		return HandoffDraft{}, err
	}
	defer tx.Rollback()
	result, err := s.handoffDraft(ctx, tx, owner, sessionID)
	if err != nil {
		return HandoffDraft{}, err
	}
	return result, tx.Commit()
}
func (s Tasks) handoffDraft(ctx context.Context, tx *sql.Tx, owner, sessionID string) (HandoffDraft, error) {
	result := HandoffDraft{SourceSessionID: sessionID, Messages: []ChatMessage{}, References: []HandoffReference{}}
	scope, err := lockScope(ctx, tx, owner, sessionID)
	if err != nil {
		return result, err
	}
	result.Scope = scope
	err = tx.QueryRowContext(ctx, `SELECT n.id,n.usn FROM ai_sessions s JOIN notes n ON n.id=s.note_id AND n.user_id=s.user_id WHERE s.id=$1 AND s.user_id=$2 AND NOT n.is_trash AND NOT n.is_deleted FOR SHARE OF n`, sessionID, owner).Scan(&result.NoteID, &result.USN)
	if err == sql.ErrNoRows {
		return result, ErrTaskNotFound
	}
	if err != nil {
		return result, err
	}
	var active bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ai_runs WHERE session_id=$1 AND status IN ('queued','running','awaiting_approval'))`, sessionID).Scan(&active); err != nil {
		return result, err
	}
	if active {
		return result, ErrTaskConflict
	}
	err = tx.QueryRowContext(ctx, `SELECT summary,include_content FROM ai_session_handoffs WHERE session_id=$1`, sessionID).Scan(&result.PreviousSummary, &result.IncludeContent)
	if err != nil && err != sql.ErrNoRows {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT message,answer,include_content,proposal_status FROM ai_runs WHERE session_id=$1 AND user_id=$2 AND status='completed' ORDER BY created_at DESC,id DESC LIMIT 10`, sessionID, owner)
	if err != nil {
		return result, err
	}
	pairs := [][]ChatMessage{}
	budget := 0
	for rows.Next() {
		var message, answer, state string
		var body bool
		if err = rows.Scan(&message, &answer, &body, &state); err != nil {
			rows.Close()
			return result, err
		}
		if state == "approved" {
			answer += "\n[User approved the previous proposal.]"
		}
		budget += len(message) + len(answer)
		if budget > 32000 {
			break
		}
		result.IncludeContent = result.IncludeContent || body
		pairs = append(pairs, []ChatMessage{{Role: "user", Content: message}, {Role: "assistant", Content: answer}})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	for i := len(pairs) - 1; i >= 0; i-- {
		result.Messages = append(result.Messages, pairs[i]...)
	}
	if len(result.Messages) == 0 && result.PreviousSummary == "" {
		return result, ErrTaskConflict
	}
	// Be conservative: all sources of the old session remain pinned even if the
	// user chooses not to mention them in the manually edited summary.
	rows, err = tx.QueryContext(ctx, `SELECT ref.note_id,ref.usn,n.usn FROM (SELECT note_id,usn FROM ai_context_references WHERE session_id=$1 UNION SELECT note_id,usn FROM ai_handoff_references WHERE session_id=$1) ref JOIN notes n ON n.id=ref.note_id ORDER BY ref.note_id,ref.usn`, sessionID)
	if err != nil {
		return result, err
	}
	seen := map[string]int{}
	for rows.Next() {
		var ref HandoffReference
		var actual int
		if err = rows.Scan(&ref.NoteID, &ref.USN, &actual); err != nil {
			rows.Close()
			return result, err
		}
		if ref.USN != actual {
			rows.Close()
			return result, ErrContextChanged
		}
		if old, exists := seen[ref.NoteID]; exists {
			if old != ref.USN {
				rows.Close()
				return result, ErrContextChanged
			}
			continue
		}
		seen[ref.NoteID] = ref.USN
		result.References = append(result.References, ref)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	if len(result.References) > s.Limits.effective().MaxReadNotes {
		return result, ErrTaskLimit
	}
	result.Digest = digest(struct {
		Owner string
		Draft HandoffDraft
	}{owner, result})
	return result, nil
}
func handoffRequestDigest(owner, note, profile string, version int64, scope Scope, p HandoffRequest) string {
	return digest(struct {
		Owner, Note, Profile string
		Version              int64
		Scope                Scope
		Request              HandoffRequest
	}{owner, note, profile, version, scope, p})
}
func (s Tasks) existingHandoff(ctx context.Context, tx *sql.Tx, owner string, p HandoffRequest, hash string) (*Session, error) {
	var result Session
	var encoded []byte
	var actual string
	var deleted bool
	info := HandoffInfo{}
	err := tx.QueryRowContext(ctx, `SELECT s.id,s.note_id,s.profile_id,s.profile_version,s.created_at,s.scope,h.request_digest,h.source_session_id,h.summary,h.include_content,(s.deleted_at IS NOT NULL) FROM ai_session_handoffs h JOIN ai_sessions s ON s.id=h.session_id WHERE s.user_id=$1 AND h.source_session_id=$2 AND h.request_id=$3 AND `+authorizedScopeSQL, owner, p.SourceSessionID, p.RequestID).Scan(&result.ID, &result.NoteID, &result.ProfileID, &result.ProfileVersion, &result.CreatedAt, &encoded, &actual, &info.SourceSessionID, &info.Text, &info.IncludeContent, &deleted)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if deleted || hash != actual {
		return nil, ErrTaskConflict
	}
	if err = json.Unmarshal(encoded, &result.Scope); err != nil {
		return nil, err
	}
	result.Handoff = &info
	return &result, nil
}
func (s Tasks) attachHandoff(ctx context.Context, tx *sql.Tx, owner string, result *Session, p HandoffRequest, hash string) error {
	draft, err := s.handoffDraft(ctx, tx, owner, p.SourceSessionID)
	if err != nil {
		return err
	}
	if draft.NoteID != result.NoteID || digest(draft.Scope) != digest(result.Scope) || draft.Digest != p.Digest {
		return ErrContextChanged
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ai_session_handoffs(session_id,source_session_id,request_id,request_digest,summary,include_content) VALUES($1,$2,$3,$4,$5,$6)`, result.ID, p.SourceSessionID, p.RequestID, hash, p.Text, draft.IncludeContent)
	if err != nil {
		return err
	}
	for _, ref := range draft.References {
		if _, err = tx.ExecContext(ctx, `INSERT INTO ai_handoff_references(session_id,note_id,usn) VALUES($1,$2,$3)`, result.ID, ref.NoteID, ref.USN); err != nil {
			return err
		}
	}
	result.Handoff = &HandoffInfo{SourceSessionID: p.SourceSessionID, Text: p.Text, IncludeContent: draft.IncludeContent}
	return nil
}
func (s Tasks) inheritHandoff(ctx context.Context, tx *sql.Tx, owner, sessionID, runID string, includeContent bool) (string, error) {
	var text string
	var body bool
	err := tx.QueryRowContext(ctx, `SELECT summary,include_content FROM ai_session_handoffs WHERE session_id=$1`, sessionID).Scan(&text, &body)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if body && !includeContent {
		return "", ErrHandoffContent
	}
	rows, err := tx.QueryContext(ctx, `SELECT ref.note_id,ref.usn,n.usn FROM ai_handoff_references ref JOIN notes n ON n.id=ref.note_id WHERE ref.session_id=$1 ORDER BY ref.note_id`, sessionID)
	if err != nil {
		return "", err
	}
	notes := []ContextNote{}
	for rows.Next() {
		var note ContextNote
		var actual int
		if err = rows.Scan(&note.NoteID, &note.USN, &actual); err != nil {
			rows.Close()
			return "", err
		}
		if note.USN != actual {
			rows.Close()
			return "", ErrContextChanged
		}
		notes = append(notes, note)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", err
	}
	if err = s.recordContext(ctx, tx, Work{Owner: owner, Run: Run{ID: runID, SessionID: sessionID}}, notes); err != nil {
		return "", err
	}
	return text, nil
}
