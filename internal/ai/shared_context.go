package ai

import (
	"context"
)

// note, viewer and grant aliases are internal SQL fragments, never request
// values. Match ShareService.HasReadPerm, including group owners/members and
// exact notebook grants (no parent inheritance or forged grant ownership).
func sharedNoteAccessSQL(note, viewer string) string {
	member := func(grant string) string {
		return `(` + grant + `.to_user_id=` + viewer + ` OR EXISTS(SELECT 1 FROM groups ag WHERE ag.id=` + grant + `.to_group_id AND ag.user_id=` + viewer + `) OR EXISTS(SELECT 1 FROM group_users am WHERE am.group_id=` + grant + `.to_group_id AND am.user_id=` + viewer + `))`
	}
	return `(EXISTS(SELECT 1 FROM users au WHERE au.id=` + note + `.user_id AND au.flag='A') AND (` +
		`EXISTS(SELECT 1 FROM share_notes an WHERE an.user_id=` + note + `.user_id AND an.note_id=` + note + `.id AND ` + member("an") + `) OR ` +
		`EXISTS(SELECT 1 FROM share_notebooks ab WHERE ab.user_id=` + note + `.user_id AND ab.notebook_id=` + note + `.notebook_id AND ` + member("ab") + `)))`
}

// Explicit shared notes never extend a notebook scope or authorize writes.
const sharedSelectedSQL = `COALESCE(s.scope->'sharedNoteIds' ? n.id::text,false)`

// The task worker has no per-read confirmation channel. Fail closed for
// private notes here; the Web client harness requests each read explicitly.
func nonPrivateNoteSQL(note string) string {
	return `NOT ` + note + `.is_private AND EXISTS(SELECT 1 FROM notebooks own_book WHERE own_book.id=` + note + `.notebook_id AND own_book.user_id=` + note + `.user_id AND ` + nonPrivateNotebookSQL("own_book") + `)`
}

func nonPrivateNotebookSQL(book string) string {
	return `EXISTS (WITH RECURSIVE ancestors AS (
		SELECT id,parent_notebook_id,is_private,is_deleted,is_trash,user_id FROM notebooks WHERE id=` + book + `.id
		UNION SELECT b.id,b.parent_notebook_id,b.is_private,b.is_deleted,b.is_trash,b.user_id FROM notebooks b JOIN ancestors a ON b.id=a.parent_notebook_id
	) SELECT 1 FROM ancestors root WHERE (root.parent_notebook_id IS NULL OR root.parent_notebook_id='')
	AND NOT EXISTS(SELECT 1 FROM ancestors a WHERE a.is_private OR a.is_deleted OR a.is_trash OR a.user_id<>` + book + `.user_id))`
}

var authorizedContextNoteSQL = `(((n.user_id=s.user_id AND s.scope->'notebookIds' ? n.notebook_id::text) OR (` + sharedSelectedSQL + ` AND n.user_id<>s.user_id AND ` + sharedNoteAccessSQL("n", "s.user_id") + `)) AND (` + nonPrivateNoteSQL("n") + `))`

type SharedContextNote struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	OwnerID   string `json:"ownerId"`
	OwnerName string `json:"ownerName"`
}

type SharedContextPage struct {
	Items      []SharedContextNote `json:"Items"`
	NextCursor string              `json:"nextCursor"`
	HasMore    bool                `json:"hasMore"`
}

// Only minimal selector metadata is returned; a direct note grant must not
// disclose its unshared notebook, sibling notes, files, or body.
func (s Tasks) AvailableSharedNotes(ctx context.Context, owner, cursor string) (SharedContextPage, error) {
	page := SharedContextPage{Items: []SharedContextNote{}}
	if !validIDs(owner) || cursor != "" && !validIDs(cursor) {
		return page, ErrTask
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT n.id,n.title,n.user_id,author.username FROM notes n JOIN users author ON author.id=n.user_id JOIN users viewer ON viewer.id=$1 WHERE viewer.flag='A' AND n.user_id<>$1 AND NOT n.is_deleted AND NOT n.is_trash AND ($2='' OR n.id>$2) AND `+sharedNoteAccessSQL("n", "$1")+` AND `+nonPrivateNoteSQL("n")+` ORDER BY n.id LIMIT 101`, owner, cursor)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var n SharedContextNote
		if err = rows.Scan(&n.ID, &n.Title, &n.OwnerID, &n.OwnerName); err != nil {
			return page, err
		}
		if len(n.Title) > 1000 || len(n.OwnerName) > 1000 {
			return page, ErrTaskLimit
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
