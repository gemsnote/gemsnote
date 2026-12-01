package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"strings"

	"github.com/lib/pq"
)

const ScopeSchema = `ALTER TABLE ai_sessions ADD COLUMN IF NOT EXISTS scope JSONB NOT NULL DEFAULT '{"notebookIds":[],"includeContent":false}';
CREATE TABLE IF NOT EXISTS ai_context_references (
 run_id CHAR(24) NOT NULL REFERENCES ai_runs(id) ON DELETE CASCADE,
 session_id CHAR(24) NOT NULL REFERENCES ai_sessions(id) ON DELETE CASCADE,
 note_id CHAR(24) NOT NULL, usn INTEGER NOT NULL,
 PRIMARY KEY(run_id,note_id));
CREATE INDEX IF NOT EXISTS idx_ai_context_session ON ai_context_references(session_id,note_id);`

// Scope is immutable. Shared notes require individual explicit grants; neither
// descendants nor all of a recipient's shared notes are implicitly included.
type Scope struct {
	NotebookIDs    []string   `json:"notebookIds"`
	SharedNoteIDs  []string   `json:"sharedNoteIds,omitempty"`
	IncludeContent bool       `json:"includeContent"`
	AllowTransfers bool       `json:"allowTransfers,omitempty"`
	Selection      *Selection `json:"selection,omitempty"`
}

func (s Scope) normalized() (Scope, error) {
	if len(s.NotebookIDs)+len(s.SharedNoteIDs) > 10 {
		return Scope{}, ErrTask
	}
	if s.Selection != nil && !s.Selection.valid() {
		return Scope{}, ErrTask
	}
	result := Scope{NotebookIDs: []string{}, IncludeContent: s.IncludeContent, AllowTransfers: s.AllowTransfers, Selection: s.Selection}
	seen := map[string]bool{}
	for _, id := range s.NotebookIDs {
		if !validIDs(id) {
			return Scope{}, ErrTask
		}
		id = strings.ToLower(id)
		if !seen[id] {
			result.NotebookIDs = append(result.NotebookIDs, id)
			seen[id] = true
		}
	}
	sort.Strings(result.NotebookIDs)
	seen = map[string]bool{}
	for _, id := range s.SharedNoteIDs {
		if !validIDs(id) {
			return Scope{}, ErrTask
		}
		id = strings.ToLower(id)
		if !seen[id] {
			result.SharedNoteIDs = append(result.SharedNoteIDs, id)
			seen[id] = true
		}
	}
	sort.Strings(result.SharedNoteIDs)
	if len(result.NotebookIDs) == 0 {
		result.AllowTransfers = false
	}
	if len(result.NotebookIDs)+len(result.SharedNoteIDs) == 0 {
		result.IncludeContent = false
	}
	return result, nil
}

// The s alias is the current session. Every history/snapshot/stream read checks
// both its notebook scope and all notes that contributed derived information.
var authorizedScopeSQL = ` EXISTS(SELECT 1 FROM notes anchor WHERE anchor.id=s.note_id AND anchor.user_id=s.user_id AND ` + nonPrivateNoteSQL("anchor") + `)
 AND NOT EXISTS (
 SELECT 1 FROM jsonb_array_elements_text(COALESCE(s.scope->'notebookIds','[]'::jsonb)) scoped(id)
 LEFT JOIN notebooks scoped_book ON scoped_book.id=scoped.id AND scoped_book.user_id=s.user_id
 WHERE scoped_book.id IS NULL OR scoped_book.is_deleted OR scoped_book.is_trash OR NOT (` + nonPrivateNotebookSQL("scoped_book") + `))
 AND NOT EXISTS (
 SELECT 1 FROM jsonb_array_elements_text(COALESCE(s.scope->'sharedNoteIds','[]'::jsonb)) chosen(id)
 LEFT JOIN notes n ON n.id=chosen.id
 WHERE n.id IS NULL OR n.user_id=s.user_id OR n.is_deleted OR n.is_trash OR NOT ` + sharedNoteAccessSQL("n", "s.user_id") + ` OR NOT (` + nonPrivateNoteSQL("n") + `))
 AND NOT EXISTS (
 SELECT 1 FROM (SELECT session_id,note_id FROM ai_context_references UNION SELECT session_id,note_id FROM ai_handoff_references) ref LEFT JOIN notes n ON n.id=ref.note_id
 WHERE ref.session_id=s.id AND (n.id IS NULL OR n.is_deleted OR n.is_trash
 OR NOT ` + authorizedContextNoteSQL + `)) `

type ContextNotebook struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	ParentID string `json:"parentId"`
}
type NotebookPage struct {
	Items      []ContextNotebook `json:"Items"`
	NextCursor string            `json:"nextCursor"`
	HasMore    bool              `json:"hasMore"`
}

// This is a complete keyset-paginated owner list, not an incremental sync page.
func (s Tasks) AvailableNotebooks(ctx context.Context, owner, cursor string) (NotebookPage, error) {
	page := NotebookPage{Items: []ContextNotebook{}}
	if !validIDs(owner) || cursor != "" && !validIDs(cursor) {
		return page, ErrTask
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT n.id,n.title,COALESCE(n.parent_notebook_id::text,'') FROM notebooks n JOIN users u ON u.id=n.user_id WHERE n.user_id=$1 AND u.flag='A' AND NOT n.is_deleted AND NOT n.is_trash AND `+nonPrivateNotebookSQL("n")+` AND ($2='' OR n.id>$2) ORDER BY n.id LIMIT 101`, owner, cursor)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var n ContextNotebook
		if err = rows.Scan(&n.ID, &n.Title, &n.ParentID); err != nil {
			return page, err
		}
		page.Items = append(page.Items, n)
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	if len(page.Items) > 100 {
		page.HasMore = true
		page.Items = page.Items[:100]
		page.NextCursor = page.Items[99].ID
	}
	return page, nil
}

// Hold scope and referenced resource locks until the caller commits. A normal
// concurrent move/delete cannot revoke the context halfway through approval.
func lockScope(ctx context.Context, tx *sql.Tx, owner, session string) (Scope, error) {
	var encoded []byte
	if err := tx.QueryRowContext(ctx, `SELECT s.scope FROM ai_sessions s WHERE s.id=$1 AND s.user_id=$2 AND s.deleted_at IS NULL AND `+authorizedScopeSQL+` FOR SHARE OF s`, session, owner).Scan(&encoded); err != nil {
		if err == sql.ErrNoRows {
			return Scope{}, ErrTaskNotFound
		}
		return Scope{}, err
	}
	var scope Scope
	if json.Unmarshal(encoded, &scope) != nil {
		return Scope{}, ErrTask
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM notebooks WHERE user_id=$1 AND id=ANY($2) AND NOT is_deleted AND NOT is_trash ORDER BY id FOR SHARE`, owner, pq.Array(scope.NotebookIDs))
	if err != nil {
		return Scope{}, err
	}
	count := 0
	for rows.Next() {
		count++
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return Scope{}, err
	}
	if count != len(scope.NotebookIDs) {
		return Scope{}, ErrTaskNotFound
	}
	rows, err = tx.QueryContext(ctx, `SELECT n.id FROM notes n WHERE n.id IN (SELECT note_id FROM ai_context_references WHERE session_id=$1 UNION SELECT note_id FROM ai_handoff_references WHERE session_id=$1) OR n.id=ANY($2) ORDER BY n.id FOR SHARE OF n`, session, pq.Array(scope.SharedNoteIDs))
	if err != nil {
		return Scope{}, err
	}
	for rows.Next() {
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return Scope{}, err
	}
	// Recheck after acquiring locks, including deletions/moves that won first.
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT `+authorizedScopeSQL+` FROM ai_sessions s WHERE s.id=$1 AND s.user_id=$2`, session, owner).Scan(&allowed)
	if err != nil {
		return Scope{}, err
	}
	if !allowed {
		return Scope{}, ErrTaskNotFound
	}
	if scope.Selection != nil {
		var noteID string
		if err = tx.QueryRowContext(ctx, `SELECT note_id FROM ai_sessions WHERE id=$1 AND user_id=$2`, session, owner).Scan(&noteID); err != nil {
			return Scope{}, err
		}
		if err = validateSelectionCurrent(ctx, tx, owner, noteID, scope.Selection); err != nil {
			return Scope{}, err
		}
	}
	return scope, nil
}

func (s Tasks) contextTx(ctx context.Context, w Work) (*sql.Tx, Scope, error) {
	tx, err := taskTx(ctx, s.DB, w.Owner)
	if err != nil {
		return nil, Scope{}, err
	}
	var valid bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ai_runs r JOIN notes n ON n.id=r.note_id AND n.user_id=r.user_id JOIN ai_sessions s ON s.id=r.session_id JOIN ai_profiles p ON p.id=s.profile_id AND p.user_id=s.user_id AND p.version=s.profile_version WHERE r.id=$1 AND r.user_id=$2 AND r.status='running' AND r.lease_token=$3 AND r.session_id=$4 AND r.note_id=$5 AND r.lease_until>now() AND NOT n.is_deleted AND NOT n.is_trash)`, w.Run.ID, w.Owner, w.Lease, w.Run.SessionID, w.Run.NoteID).Scan(&valid)
	if err != nil || !valid {
		tx.Rollback()
		if err == nil {
			err = ErrTaskConflict
		}
		return nil, Scope{}, err
	}
	scope, err := lockScope(ctx, tx, w.Owner, w.Run.SessionID)
	if err != nil {
		tx.Rollback()
		return nil, Scope{}, err
	}
	return tx, scope, nil
}

type ContextNote struct {
	NoteID     string   `json:"noteId"`
	NotebookID string   `json:"notebookId"`
	Title      string   `json:"title"`
	Tags       []string `json:"tags"`
	USN        int      `json:"usn"`
	Markdown   bool     `json:"markdown"`
	Content    string   `json:"content,omitempty"`
	NextOffset int      `json:"nextOffset,omitempty"`
	HasMore    bool     `json:"hasMore"`
	ReadOnly   bool     `json:"readOnly,omitempty"`
	OwnerID    string   `json:"ownerId,omitempty"`
}
type ContextPage struct {
	Notes      []ContextNote `json:"notes"`
	NextCursor string        `json:"nextCursor"`
	HasMore    bool          `json:"hasMore"`
}

func (s Tasks) recordContext(ctx context.Context, tx *sql.Tx, w Work, notes []ContextNote) error {
	for _, n := range notes {
		var pinned int
		if err := tx.QueryRowContext(ctx, `INSERT INTO ai_context_references(run_id,session_id,note_id,usn) VALUES($1,$2,$3,$4) ON CONFLICT(run_id,note_id) DO UPDATE SET usn=ai_context_references.usn RETURNING usn`, w.Run.ID, w.Run.SessionID, n.NoteID, n.USN).Scan(&pinned); err != nil {
			return err
		}
		if pinned != n.USN {
			return ErrNoteChanged
		}
	}
	var runCount, sessionCount int
	err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM ai_context_references WHERE run_id=$1),(SELECT count(DISTINCT note_id) FROM ai_context_references WHERE session_id=$2)`, w.Run.ID, w.Run.SessionID).Scan(&runCount, &sessionCount)
	if err != nil {
		return err
	}
	if runCount > s.Limits.effective().MaxReadNotes || sessionCount > 200 {
		return ErrTaskLimit
	}
	return nil
}

func validateRunReferences(ctx context.Context, tx *sql.Tx, owner, id string) error {
	var valid bool
	err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM ai_context_references ref JOIN ai_sessions s ON s.id=ref.session_id LEFT JOIN notes n ON n.id=ref.note_id WHERE ref.run_id=$1 AND s.user_id=$2 AND (n.id IS NULL OR n.usn<>ref.usn OR NOT `+authorizedContextNoteSQL+`))`, id, owner).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return ErrNoteChanged
	}
	return nil
}

func (s Tasks) ValidateContext(ctx context.Context, w Work) error {
	tx, _, err := s.contextTx(ctx, w)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = validateRunReferences(ctx, tx, w.Owner, w.Run.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// Search is a literal case-insensitive substring. Tags use AND semantics.
// A metadata-only scope never searches or returns other notes' bodies.
func (s Tasks) SearchContext(ctx context.Context, w Work, query string, tags []string, cursor string, limit int) (ContextPage, error) {
	page := ContextPage{Notes: []ContextNote{}}
	query = strings.TrimSpace(query)
	if len(query) == 0 && len(tags) == 0 || len(query) > 200 || len(tags) > 5 || cursor != "" && !validIDs(cursor) || limit < 1 || limit > 10 {
		return page, ErrTask
	}
	for _, tag := range tags {
		if strings.TrimSpace(tag) == "" || len(tag) > 100 {
			return page, ErrTask
		}
	}
	if tags == nil {
		tags = []string{}
	}
	tx, scope, err := s.contextTx(ctx, w)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if len(scope.NotebookIDs)+len(scope.SharedNoteIDs) == 0 {
		return page, ErrTaskNotFound
	}
	rows, err := tx.QueryContext(ctx, `SELECT n.id,CASE WHEN n.user_id=$1 THEN n.notebook_id::text ELSE '' END,n.title,n.tags,n.usn,n.is_markdown,n.user_id<>$1,n.user_id FROM notes n JOIN note_contents c ON c.id=n.id AND c.user_id=n.user_id JOIN ai_sessions s ON s.id=$2 WHERE `+authorizedContextNoteSQL+` AND n.id<>$3 AND NOT n.is_deleted AND NOT n.is_trash AND (strpos(lower(n.title),lower($4))>0 OR ($5 AND strpos(lower(c.content),lower($4))>0)) AND n.tags @> $6::text[] AND ($7='' OR n.id>$7) ORDER BY n.id LIMIT $8 FOR SHARE OF n,c`, w.Owner, w.Run.SessionID, w.Run.NoteID, query, scope.IncludeContent, pq.Array(tags), cursor, limit+1)
	if err != nil {
		return page, err
	}
	for rows.Next() {
		var n ContextNote
		if err = rows.Scan(&n.NoteID, &n.NotebookID, &n.Title, pq.Array(&n.Tags), &n.USN, &n.Markdown, &n.ReadOnly, &n.OwnerID); err != nil {
			rows.Close()
			return page, err
		}
		page.Notes = append(page.Notes, n)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return page, err
	}
	if len(page.Notes) > limit {
		page.HasMore = true
		page.Notes = page.Notes[:limit]
		page.NextCursor = page.Notes[limit-1].NoteID
	}
	if err = s.recordContext(ctx, tx, w, page.Notes); err != nil {
		return page, err
	}
	return page, tx.Commit()
}

func (s Tasks) ReadContext(ctx context.Context, w Work, noteID string, offset int) (ContextNote, error) {
	var n ContextNote
	if !validIDs(noteID) || noteID == w.Run.NoteID || offset < 0 || offset > 1024*1024 {
		return n, ErrTask
	}
	tx, scope, err := s.contextTx(ctx, w)
	if err != nil {
		return n, err
	}
	defer tx.Rollback()
	var content string
	var length int
	err = tx.QueryRowContext(ctx, `SELECT n.id,CASE WHEN n.user_id=$2 THEN n.notebook_id::text ELSE '' END,n.title,n.tags,n.usn,n.is_markdown,CASE WHEN $4 THEN substring(c.content FROM ($5+1) FOR 8000) ELSE '' END,CASE WHEN $4 THEN char_length(c.content) ELSE 0 END,n.user_id<>$2,n.user_id FROM notes n JOIN note_contents c ON c.id=n.id AND c.user_id=n.user_id JOIN ai_sessions s ON s.id=$3 WHERE n.id=$1 AND `+authorizedContextNoteSQL+` AND NOT n.is_deleted AND NOT n.is_trash FOR SHARE OF n,c`, noteID, w.Owner, w.Run.SessionID, scope.IncludeContent, offset).Scan(&n.NoteID, &n.NotebookID, &n.Title, pq.Array(&n.Tags), &n.USN, &n.Markdown, &content, &length, &n.ReadOnly, &n.OwnerID)
	if err == sql.ErrNoRows {
		return n, ErrTaskNotFound
	}
	if err != nil {
		return n, err
	}
	if scope.IncludeContent {
		n.Content = content
		n.HasMore = offset+8000 < length
		if n.HasMore {
			n.NextOffset = offset + 8000
		}
	}
	if err = s.recordContext(ctx, tx, w, []ContextNote{n}); err != nil {
		return n, err
	}
	return n, tx.Commit()
}

func (s Tasks) ContextNotebooks(ctx context.Context, w Work) ([]ContextNotebook, error) {
	tx, scope, err := s.contextTx(ctx, w)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	result := []ContextNotebook{}
	rows, err := tx.QueryContext(ctx, `SELECT id,title,CASE WHEN parent_notebook_id=ANY($2) THEN parent_notebook_id::text ELSE '' END FROM notebooks WHERE user_id=$1 AND id=ANY($2) AND NOT is_deleted AND NOT is_trash ORDER BY id`, w.Owner, pq.Array(scope.NotebookIDs))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var n ContextNotebook
		if err = rows.Scan(&n.ID, &n.Title, &n.ParentID); err != nil {
			rows.Close()
			return nil, err
		}
		result = append(result, n)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return result, tx.Commit()
}
