package db

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/gemsnote/gemsnote/internal/notefiles"
	"github.com/lib/pq"
	"gopkg.in/mgo.v2/bson"
)

var ErrNoteContentConflict = errors.New("conflict")

func AtomicNoteContentAvailable() bool {
	p, ok := globalDatabase.(*PostgresDatabase)
	return ok && p.db != nil
}

// SaveNoteContentCAS commits the body, its final USN, history and image index
// together. A metadata write earlier in the request cannot authorize a later
// unconditional body overwrite after an AI approval or another server's save.
func SaveNoteContentCAS(ctx context.Context, owner, noteID string, expectedUSN int, content, abstract string, updated time.Time, history info.EachHistory) (int, error) {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok || p.db == nil {
		return 0, errors.New("transactional note store unavailable")
	}
	return p.saveNoteContentCAS(ctx, owner, noteID, expectedUSN, content, abstract, updated, history)
}

func (p *PostgresDatabase) saveNoteContentCAS(ctx context.Context, owner, noteID string, expectedUSN int, content, abstract string, updated time.Time, history info.EachHistory) (int, error) {
	if !bson.IsObjectIdHex(owner) || !bson.IsObjectIdHex(noteID) || expectedUSN < 0 {
		return 0, ErrNoteContentConflict
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// Use the same account arbitration and lock order as AI task transactions.
	// No model/network operation runs while this transaction is open.
	if err = ai.LockNoteAccount(ctx, tx, owner); err != nil {
		return 0, err
	}
	var flag string
	if err = tx.QueryRowContext(ctx, `SELECT flag FROM users WHERE id=$1 FOR UPDATE`, owner).Scan(&flag); err != nil || flag != "A" {
		return 0, ErrNoteContentConflict
	}
	var usn int
	var oldContent, cover string
	var markdown bool
	err = tx.QueryRowContext(ctx, `SELECT n.usn,c.content,n.img_src,n.is_markdown FROM notes n JOIN note_contents c ON c.id=n.id AND c.user_id=n.user_id WHERE n.id=$1 AND n.user_id=$2 AND NOT n.is_deleted FOR UPDATE OF n,c`, noteID, owner).Scan(&usn, &oldContent, &cover, &markdown)
	if err == sql.ErrNoRows || err == nil && (usn != expectedUSN || history.Content != oldContent || history.IsMarkdown != markdown) {
		return 0, ErrNoteContentConflict
	}
	if err != nil {
		return 0, err
	}
	// Current-body history retains attachments, while images come from the new
	// owned membership. Never carry stale image membership into the new version.
	files := []info.NoteFile{}
	for _, file := range history.Files {
		if file.IsAttach {
			files = append(files, file)
		}
	}
	ids := notefiles.ImageIDs(cover, content)
	rows, err := tx.QueryContext(ctx, `SELECT id,title,type FROM files WHERE user_id=$1 AND id=ANY($2) ORDER BY id FOR UPDATE`, owner, pq.Array(ids))
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var file info.NoteFile
		if err = rows.Scan(&file.FileId, &file.Title, &file.Type); err != nil {
			rows.Close()
			return 0, err
		}
		files = append(files, file)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	history.HistoryId = bson.NewObjectId()
	history.Content, history.Files = content, files
	history.UpdatedTime, history.UpdatedUserId = time.Now().UTC(), bson.ObjectIdHex(owner)
	if err = writeNoteHistory(ctx, tx, owner, noteID, content, cover, history); err != nil {
		return 0, err
	}
	var next int
	if err = tx.QueryRowContext(ctx, `UPDATE users SET usn=usn+1 WHERE id=$1 RETURNING usn`, owner).Scan(&next); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE notes SET usn=$3,updated_time=$4,updated_user_id=$2 WHERE id=$1 AND user_id=$2`, noteID, owner, next, updated); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE note_contents SET content=$3,abstract=$4,updated_time=$5,updated_user_id=$2 WHERE id=$1 AND user_id=$2`, noteID, owner, content, abstract, updated); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM note_images WHERE note_id=$1`, noteID); err != nil {
		return 0, err
	}
	for _, file := range files {
		if !file.IsAttach {
			if _, err = tx.ExecContext(ctx, `INSERT INTO note_images(id,note_id,image_id) VALUES($1,$2,$3)`, bson.NewObjectId().Hex(), noteID, file.FileId); err != nil {
				return 0, err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return next, nil
}

// Keep the sentinel used by the shared history/image retention implementation
// internal to the business layer; clients continue receiving existing codes.
func NoteContentConflict(err error) bool {
	return errors.Is(err, ErrNoteContentConflict) || errors.Is(err, ai.ErrNoteChanged)
}
