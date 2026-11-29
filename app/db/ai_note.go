package db

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/gemsnote/gemsnote/internal/notefiles"
	"github.com/lib/pq"
	"gopkg.in/mgo.v2/bson"
)

// WriteAINote is the transactional business writer used by approval. The
// caller supplies a manifest captured under the content/history mutation lock.
// SQL locks and comparisons also protect against other server instances.
func WriteAINote(ctx context.Context, tx *sql.Tx, owner string, before ai.NoteSnapshot, after ai.Proposal, history info.EachHistory) (int, error) {
	if after.Transfer != nil || !bson.IsObjectIdHex(owner) || !bson.IsObjectIdHex(before.NoteID) || len(after.Title) > 1000 || len(after.Content) > 1024*1024 || len(after.Tags) > 100 {
		return 0, ai.ErrTask
	}
	var title, content, cover, notebook string
	var tags []string
	var markdown bool
	var usn int
	err := tx.QueryRowContext(ctx, `SELECT n.title,c.content,n.tags,n.is_markdown,n.usn,n.img_src,n.notebook_id FROM notes n JOIN note_contents c ON c.id=n.id AND c.user_id=n.user_id WHERE n.id=$1 AND n.user_id=$2 AND NOT n.is_deleted AND NOT n.is_trash FOR UPDATE OF n,c`, before.NoteID, owner).Scan(&title, &content, pq.Array(&tags), &markdown, &usn, &cover, &notebook)
	if err == sql.ErrNoRows {
		return 0, ai.ErrTaskNotFound
	}
	if err != nil {
		return 0, err
	}
	if before.NotebookID != "" && before.NotebookID != notebook || usn != before.USN || title != before.Title || content != before.Content || markdown != before.Markdown || !sameTags(tags, before.Tags) || history.Content != content || history.IsMarkdown != markdown {
		return 0, ai.ErrNoteChanged
	}
	if err := ai.ValidateRichTextProposal(before, after); err != nil {
		return 0, err
	}
	seen := map[string]bool{}
	normalized := []string{}
	for _, tag := range after.Tags {
		if len(tag) > 100 {
			return 0, ai.ErrTask
		}
		tag = strings.TrimSpace(tag)
		if tag != "" && !seen[tag] {
			normalized = append(normalized, tag)
			seen[tag] = true
		}
	}
	if err = writeNoteHistory(ctx, tx, owner, before.NoteID, after.Content, cover, history); err != nil {
		return 0, err
	}
	var next int
	if err = tx.QueryRowContext(ctx, `UPDATE users SET usn=usn+1 WHERE id=$1 AND flag='A' RETURNING usn`, owner).Scan(&next); err != nil {
		return 0, err
	}
	now := time.Now().UTC()
	_, err = tx.ExecContext(ctx, `UPDATE notes SET title=$3,tags=$4,usn=$5,updated_time=$6,updated_user_id=$2,block_external_media=block_external_media OR $7 WHERE id=$1 AND user_id=$2`, before.NoteID, owner, after.Title, pq.Array(normalized), next, now, after.Content != content)
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE note_contents SET content=$3,abstract=CASE WHEN content<>$3 THEN '' ELSE abstract END,updated_time=$4,updated_user_id=$2 WHERE id=$1 AND user_id=$2`, before.NoteID, owner, after.Content, now)
	if err != nil {
		return 0, err
	}
	// Rebuild membership in the same transaction as the body. Removed images
	// retain their file records and bytes for pre-edit history restoration.
	if _, err = tx.ExecContext(ctx, `DELETE FROM note_images WHERE note_id=$1`, before.NoteID); err != nil {
		return 0, err
	}
	for _, image := range notefiles.ImageIDs(cover, after.Content) {
		_, err = tx.ExecContext(ctx, `INSERT INTO note_images(id,note_id,image_id) SELECT $1,$2,id FROM files WHERE id=$3 AND user_id=$4`, bson.NewObjectId().Hex(), before.NoteID, image, owner)
		if err != nil {
			return 0, err
		}
	}
	// Recount both new and removed tags. A removed last reference becomes a
	// sync-visible tombstone so native clients also remove that tag.
	affected := append([]string{}, normalized...)
	for _, tag := range tags {
		if !seen[tag] && strings.TrimSpace(tag) != "" {
			affected = append(affected, tag)
			seen[tag] = true
		}
	}
	if err = recountAITags(ctx, tx, owner, affected, now); err != nil {
		return 0, err
	}
	return next, nil
}

func recountAITags(ctx context.Context, tx *sql.Tx, owner string, affected []string, now time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO tags(id,tags) VALUES($1,ARRAY(SELECT DISTINCT unnest(tags) FROM notes WHERE user_id=$1 AND NOT is_deleted AND NOT is_trash)) ON CONFLICT(id) DO UPDATE SET tags=EXCLUDED.tags`, owner)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, tag := range affected {
		if strings.TrimSpace(tag) == "" || seen[tag] {
			continue
		}
		seen[tag] = true
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM notes WHERE user_id=$1 AND $2=ANY(tags) AND NOT is_deleted AND NOT is_trash`, owner, tag).Scan(&count); err != nil {
			return err
		}
		var tagID string
		var usn int
		err = tx.QueryRowContext(ctx, `SELECT id FROM note_tags WHERE user_id=$1 AND tag=$2 ORDER BY id LIMIT 1 FOR UPDATE`, owner, tag).Scan(&tagID)
		if err == sql.ErrNoRows {
			if count == 0 {
				continue
			}
			if err = tx.QueryRowContext(ctx, `UPDATE users SET usn=usn+1 WHERE id=$1 RETURNING usn`, owner).Scan(&usn); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO note_tags(id,user_id,tag,usn,count) VALUES($1,$2,$3,$4,$5)`, bson.NewObjectId().Hex(), owner, tag, usn, count)
		} else if err == nil {
			if err = tx.QueryRowContext(ctx, `UPDATE users SET usn=usn+1 WHERE id=$1 RETURNING usn`, owner).Scan(&usn); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE note_tags SET is_deleted=$5,usn=$3,updated_time=$4,count=$6 WHERE id=$1 AND user_id=$2`, tagID, owner, usn, now, count == 0, count)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func sameTags(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
