package db

import (
	"context"
	"errors"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/gemsnote/gemsnote/internal/notefiles"
	"github.com/lib/pq"
	"gopkg.in/mgo.v2/bson"
	"time"
)

const SharedCopySchema = `CREATE TABLE IF NOT EXISTS shared_copy_sources (
 user_id CHAR(24) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 owner_id CHAR(24) NOT NULL, source_id CHAR(24) NOT NULL, kind TEXT NOT NULL CHECK(kind IN ('note','notebook')),
 target_id CHAR(24) NOT NULL, root_id TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 PRIMARY KEY(user_id,kind,target_id));
 CREATE INDEX IF NOT EXISTS idx_shared_copy_source ON shared_copy_sources(user_id,owner_id,kind,source_id);`

type SharedCopyTarget struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	USN      int    `json:"usn"`
	ParentID string `json:"parentId"`
}

func SharedCopyTargets(user, owner, source, kind, root string) ([]SharedCopyTarget, error) {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return nil, errors.New("saveFailed")
	}
	if !bson.IsObjectIdHex(user) || !bson.IsObjectIdHex(owner) || !bson.IsObjectIdHex(source) || (kind != "note" && kind != "notebook") {
		return nil, errors.New("invalidRequest")
	}
	table, parent := "notes", "notebook_id"
	if kind == "notebook" {
		table = "notebooks"
		parent = "parent_notebook_id"
	}
	rows, err := p.db.Query(`SELECT t.id,t.title,t.usn,COALESCE(t.`+parent+`::text,'') FROM shared_copy_sources s JOIN `+table+` t ON t.id=s.target_id AND t.user_id=s.user_id WHERE s.user_id=$1 AND s.owner_id=$2 AND s.source_id=$3 AND s.kind=$4 AND ($5='' OR s.root_id=$5) AND NOT t.is_deleted AND NOT t.is_trash ORDER BY s.created_at DESC,t.id`, user, owner, source, kind, root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []SharedCopyTarget{}
	for rows.Next() {
		var item SharedCopyTarget
		if err = rows.Scan(&item.ID, &item.Title, &item.USN, &item.ParentID); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
func RecordSharedCopy(user, owner, source, kind, target, root string) error {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return errors.New("saveFailed")
	}
	_, err := p.db.Exec(`INSERT INTO shared_copy_sources(user_id,owner_id,source_id,kind,target_id,root_id) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(user_id,kind,target_id) DO NOTHING`, user, owner, source, kind, target, root)
	return err
}
func SharedCopyFamily(user, target, kind string) (string, error) {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return "", errors.New("saveFailed")
	}
	var root string
	err := p.db.QueryRow(`SELECT root_id FROM shared_copy_sources WHERE user_id=$1 AND target_id=$2 AND kind=$3`, user, target, kind).Scan(&root)
	return root, err
}

// Serialize duplicate detection and copying for one source across server processes.
func LockSharedCopy(user, owner, source, kind string, jobs ...string) (func(), error) {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return nil, errors.New("saveFailed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, err := p.db.BeginTx(context.Background(), nil)
	if err != nil {
		return nil, err
	}
	key := "shared-copy:" + user + ":" + owner + ":" + kind + ":" + source
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, key); err != nil {
		tx.Rollback()
		return nil, err
	}
	for _, id := range jobs {
		jobKey := "shared-copy:" + user + "::notebook-job:" + id
		if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, jobKey); err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	return func() { tx.Rollback() }, nil
}

// Cancellation must not wait behind the batch whose next item it must stop.
func TryLockSharedCopy(user, owner, source, kind string) (func(), bool, error) {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return nil, false, errors.New("saveFailed")
	}
	tx, err := p.db.Begin()
	if err != nil {
		return nil, false, err
	}
	key := "shared-copy:" + user + ":" + owner + ":" + kind + ":" + source
	var acquired bool
	if err = tx.QueryRow(`SELECT pg_try_advisory_xact_lock(hashtextextended($1,0))`, key).Scan(&acquired); err != nil || !acquired {
		tx.Rollback()
		return nil, false, err
	}
	return func() { tx.Rollback() }, true, nil
}

// Replace an owned note atomically; prepared attachments are private staging
// records with no visible note. Existing attachment files remain in history.
func UpdateSharedCopy(user, target, stage string, expected int, source info.Note, content string, history info.EachHistory, receipts ...NotebookCopyReceipt) error {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return errors.New("saveFailed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = ai.LockNoteAccount(ctx, tx, user); err != nil {
		return err
	}
	var usn int
	var old, cover string
	if err = tx.QueryRowContext(ctx, `SELECT n.usn,c.content,n.img_src FROM notes n JOIN note_contents c ON c.id=n.id AND c.user_id=n.user_id WHERE n.id=$1 AND n.user_id=$2 AND NOT n.is_deleted AND NOT n.is_trash FOR UPDATE OF n,c`, target, user).Scan(&usn, &old, &cover); err != nil {
		return err
	}
	if usn != expected || old != history.Content {
		return errors.New("conflict")
	}
	if err = writeNoteHistory(ctx, tx, user, target, old, cover, history); err != nil {
		return err
	}
	var next int
	if source.Tags == nil {
		source.Tags = []string{}
	}
	if err = tx.QueryRowContext(ctx, `UPDATE users SET usn=usn+1 WHERE id=$1 RETURNING usn`, user).Scan(&next); err != nil {
		return err
	}
	queries := []struct {
		q    string
		args []interface{}
	}{
		{`DELETE FROM attachs WHERE note_id=$1 AND upload_user_id=$2`, []interface{}{target, user}},
		{`UPDATE attachs SET note_id=$1 WHERE note_id=$2 AND upload_user_id=$3`, []interface{}{target, stage, user}},
		{`DELETE FROM note_images WHERE note_id=$1`, []interface{}{target}},
		{`UPDATE notes SET title=$3,tags=$4,is_markdown=$5,description=$6,img_src='',usn=$7,updated_time=now(),updated_user_id=$2,block_external_media=block_external_media OR $8,is_private=is_private OR $9,attach_num=(SELECT count(*) FROM attachs WHERE note_id=$1) WHERE id=$1 AND user_id=$2`, []interface{}{target, user, source.Title, pq.Array(source.Tags), source.IsMarkdown, source.Desc, next, source.BlockExternalMedia, source.IsPrivate}},
		{`UPDATE note_contents SET content=$3,updated_time=now(),updated_user_id=$2 WHERE id=$1 AND user_id=$2`, []interface{}{target, user, content}},
	}
	for _, q := range queries {
		if _, err = tx.ExecContext(ctx, q.q, q.args...); err != nil {
			return err
		}
	}
	for _, id := range notefiles.ImageIDs("", content) {
		if _, err = tx.ExecContext(ctx, `INSERT INTO note_images(id,note_id,image_id) SELECT $1,$2,id FROM files WHERE id=$3 AND user_id=$4`, bson.NewObjectId().Hex(), target, id, user); err != nil {
			return err
		}
	}
	if len(receipts) > 0 {
		if err = advanceNotebookCopy(ctx, tx, user, receipts[0], true); err != nil {
			return err
		}
	}
	return tx.Commit()
}
