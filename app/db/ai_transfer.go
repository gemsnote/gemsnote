package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/gemsnote/gemsnote/internal/notefiles"
	"github.com/lib/pq"
	"gopkg.in/mgo.v2/bson"
)

// WriteAIMove participates in the approval transaction. It preserves the
// source ID, body, files and creation time, and reuses the ordinary AI history
// writer and image-retention protocol. Tags and body metadata stay unchanged.
// The approval layer must first validate the immutable transfer proposal.
func WriteAIMove(ctx context.Context, tx *sql.Tx, owner string, p ai.TransferProposal, history info.EachHistory) (int, error) {
	if p.Operation != "move" || !bson.IsObjectIdHex(owner) || !bson.IsObjectIdHex(p.Source.NoteID) || !bson.IsObjectIdHex(p.TargetNotebook.ID) || p.ResultNoteID != p.Source.NoteID || p.Source.NotebookID == p.TargetNotebook.ID {
		return 0, ai.ErrTask
	}
	before := ai.NoteSnapshot{NoteID: p.Source.NoteID}
	var cover string
	err := tx.QueryRowContext(ctx, `SELECT n.notebook_id,n.title,n.tags,n.usn,n.is_markdown,c.content,n.img_src FROM notes n JOIN note_contents c ON c.id=n.id AND c.user_id=n.user_id WHERE n.id=$1 AND n.user_id=$2 AND NOT n.is_deleted AND NOT n.is_trash FOR UPDATE OF n,c`, p.Source.NoteID, owner).Scan(&before.NotebookID, &before.Title, pq.Array(&before.Tags), &before.USN, &before.Markdown, &before.Content, &cover)
	if err == sql.ErrNoRows {
		return 0, ai.ErrTaskNotFound
	}
	if err != nil {
		return 0, err
	}
	if before.NotebookID != p.Source.NotebookID || before.Title != p.Source.Title || before.USN != p.Source.USN || before.Markdown != p.Source.Markdown || !sameTags(before.Tags, p.Source.Tags) || ai.ContentDigest(before.Content) != p.Source.ContentDigest || history.Content != before.Content || history.IsMarkdown != before.Markdown {
		return 0, ai.ErrNoteChanged
	}
	books, err := lockAITransferBooks(ctx, tx, owner, p)
	if err != nil {
		return 0, err
	}
	if err = writeNoteHistory(ctx, tx, owner, before.NoteID, before.Content, cover, history); err != nil {
		return 0, err
	}
	var usn int
	if err = tx.QueryRowContext(ctx, `UPDATE users SET usn=usn+1 WHERE id=$1 AND flag='A' RETURNING usn`, owner).Scan(&usn); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE notes SET notebook_id=$3,usn=$4,updated_time=CURRENT_TIMESTAMP,updated_user_id=$2 WHERE id=$1 AND user_id=$2`, before.NoteID, owner, p.TargetNotebook.ID, usn); err != nil {
		return 0, err
	}
	for _, id := range []string{p.Source.NotebookID, p.TargetNotebook.ID} {
		if _, exists := books[id]; exists {
			if err = recountAITransferBook(ctx, tx, owner, id); err != nil {
				return 0, err
			}
		}
	}
	return usn, nil
}

func lockAITransferBooks(ctx context.Context, tx *sql.Tx, owner string, p ai.TransferProposal) (map[string]ai.TransferNotebook, error) {
	// Lock in stable order, including a valid source notebook when present.
	// An orphaned owned source can still be moved/copied to an owned target.
	rows, err := tx.QueryContext(ctx, `SELECT id,title,COALESCE(parent_notebook_id::text,''),usn FROM notebooks WHERE user_id=$1 AND id=ANY($2) AND NOT is_deleted AND NOT is_trash ORDER BY id FOR UPDATE`, owner, pq.Array([]string{p.Source.NotebookID, p.TargetNotebook.ID}))
	if err != nil {
		return nil, err
	}
	books := map[string]ai.TransferNotebook{}
	for rows.Next() {
		var b ai.TransferNotebook
		if err = rows.Scan(&b.ID, &b.Title, &b.ParentID, &b.USN); err != nil {
			rows.Close()
			return nil, err
		}
		books[b.ID] = b
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	target, exists := books[p.TargetNotebook.ID]
	if !exists {
		return nil, ai.ErrTaskNotFound
	}
	if target != p.TargetNotebook {
		return nil, ai.ErrNoteChanged
	}
	from, exists := books[p.Source.NotebookID]
	if p.SourceNotebook == nil && exists || p.SourceNotebook != nil && (!exists || from != *p.SourceNotebook) {
		return nil, ai.ErrNoteChanged
	}
	return books, nil
}

func recountAITransferBook(ctx context.Context, tx *sql.Tx, owner, id string) error {
	// Both counts and notebook USNs are sync-visible in the same commit. A
	// pre-existing stale count is repaired rather than incremented blindly.
	var next int
	if err := tx.QueryRowContext(ctx, `UPDATE users SET usn=usn+1 WHERE id=$1 RETURNING usn`, owner).Scan(&next); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE notebooks SET number_notes=(SELECT count(*) FROM notes WHERE user_id=$1 AND notebook_id=$2 AND NOT is_deleted AND NOT is_trash),usn=$3,updated_time=CURRENT_TIMESTAMP WHERE user_id=$1 AND id=$2`, owner, id, next)
	return err
}

// WriteAICopy creates an independent owned note, without inherited sharing,
// publication settings or history. Receipt creation precedes this transaction;
// only committing the new note/attachments consumes those durable receipts.
func WriteAICopy(ctx context.Context, tx *sql.Tx, owner, runID string, p ai.TransferProposal, root string, maxFileBytes int64, siteOrigins ...string) (int, error) {
	if p.Operation != "copy" || !bson.IsObjectIdHex(owner) || !bson.IsObjectIdHex(runID) || !bson.IsObjectIdHex(p.Source.NoteID) || !bson.IsObjectIdHex(p.ResultNoteID) || !bson.IsObjectIdHex(p.TargetNotebook.ID) || p.ResultNoteID == p.Source.NoteID {
		return 0, ai.ErrTask
	}
	before, err := ai.ValidateTransferSource(ctx, tx, owner, p.Source)
	if err != nil {
		return 0, err
	}
	if _, err = lockAITransferBooks(ctx, tx, owner, p); err != nil {
		return 0, err
	}
	if err = ai.ValidateTransferManifest(ctx, tx, p); err != nil {
		return 0, err
	}
	if maxFileBytes < 0 {
		return 0, ai.ErrTask
	}
	if maxFileBytes > ai.MaxTransferAttachmentBytes {
		maxFileBytes = ai.MaxTransferAttachmentBytes
	}
	type attachment struct {
		id, path, title, kind string
		size                  int64
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,path,title,type,size FROM attachs WHERE note_id=$1 ORDER BY id LIMIT 101 FOR SHARE`, before.NoteID)
	if err != nil {
		return 0, err
	}
	var records []attachment
	for rows.Next() {
		var a attachment
		if err = rows.Scan(&a.id, &a.path, &a.title, &a.kind, &a.size); err != nil {
			rows.Close()
			return 0, err
		}
		records = append(records, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	if len(records) != len(p.Attachments) {
		return 0, ai.ErrNoteChanged
	}
	for i, a := range records {
		if a.id != p.Attachments[i].ID || a.size < 0 || a.size > maxFileBytes {
			return 0, ai.ErrTaskLimit
		}
		var receipt string
		if err = tx.QueryRowContext(ctx, `SELECT id FROM ai_file_copies WHERE id=$1 AND user_id=$2 AND run_id=$3 AND note_id=$4 FOR UPDATE`, p.Attachments[i].ResultID, owner, runID, p.ResultNoteID).Scan(&receipt); err != nil {
			if err == sql.ErrNoRows {
				err = ai.ErrTaskConflict
			}
			return 0, err
		}
	}
	files := make([]notefiles.CopiedFile, len(records))
	mapping := map[string]string{}
	for i, a := range records {
		files[i], err = notefiles.CopyAttachment(ctx, root, owner, p.Attachments[i].ResultID, a.path, a.size)
		if err != nil {
			return 0, &ai.AttachmentError{ID: a.id, Err: err}
		}
		mapping[a.id] = p.Attachments[i].ResultID
	}
	if err = ai.ValidateTransferManifest(ctx, tx, p); err != nil {
		return 0, err
	}
	body := notefiles.RewriteAttachmentLinks(before.Content, mapping, siteOrigins...)
	var cover string
	if err = tx.QueryRowContext(ctx, `SELECT img_src FROM notes WHERE id=$1 AND user_id=$2`, before.NoteID, owner).Scan(&cover); err != nil {
		return 0, err
	}
	if err = protectNoteImageReferences(ctx, tx, owner, map[string]interface{}{"content": body, "cover": cover}); err != nil {
		return 0, err
	}
	var usn int
	if err = tx.QueryRowContext(ctx, `UPDATE users SET usn=usn+1 WHERE id=$1 AND flag='A' RETURNING usn`, owner).Scan(&usn); err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO notes(id,user_id,created_user_id,notebook_id,title,description,src,img_src,tags,is_star,is_markdown,attach_num,usn,updated_user_id,block_external_media)
 SELECT $1,$2,$2,$3,title,description,src,img_src,tags,is_star,is_markdown,$4,$5,$2,block_external_media FROM notes WHERE id=$6 AND user_id=$2`, p.ResultNoteID, owner, p.TargetNotebook.ID, len(records), usn, before.NoteID)
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO note_contents(id,user_id,content,updated_user_id) VALUES($1,$2,$3,$2)`, p.ResultNoteID, owner, body); err != nil {
		return 0, err
	}
	for i, a := range records {
		_, err = tx.ExecContext(ctx, `INSERT INTO attachs(id,note_id,upload_user_id,name,title,size,type,path) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, p.Attachments[i].ResultID, p.ResultNoteID, owner, files[i].Name, a.title, a.size, a.kind, files[i].Path)
		if err != nil {
			return 0, err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM ai_file_copies WHERE id=$1 AND user_id=$2 AND run_id=$3 AND note_id=$4`, p.Attachments[i].ResultID, owner, runID, p.ResultNoteID); err != nil {
			return 0, err
		}
	}
	for _, image := range notefiles.ImageIDs(cover, body) {
		if _, err = tx.ExecContext(ctx, `INSERT INTO note_images(id,note_id,image_id) SELECT $1,$2,id FROM files WHERE id=$3 AND user_id=$4`, bson.NewObjectId().Hex(), p.ResultNoteID, image, owner); err != nil {
			return 0, err
		}
	}
	if err = recountAITags(ctx, tx, owner, before.Tags, time.Now().UTC()); err != nil {
		return 0, err
	}
	if err = recountAITransferBook(ctx, tx, owner, p.TargetNotebook.ID); err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE users SET attach_num=(SELECT count(*) FROM attachs WHERE upload_user_id=$1),attach_size=(SELECT COALESCE(sum(size),0) FROM attachs WHERE upload_user_id=$1) WHERE id=$1`, owner)
	return usn, err
}
