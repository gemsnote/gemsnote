package db

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/internal/ai"
	"gopkg.in/mgo.v2/bson"
)

// Ordinary saves and AI mutations share history and image-retention writes.
// Metadata-only moves must not normalize tags or clear unchanged abstracts.
func writeNoteHistory(ctx context.Context, tx *sql.Tx, owner, noteID, content, cover string, history info.EachHistory) error {
	var oldJSON []byte
	err := tx.QueryRowContext(ctx, `SELECT histories FROM note_content_histories WHERE id=$1 AND user_id=$2 FOR UPDATE`, noteID, owner).Scan(&oldJSON)
	var histories []info.EachHistory
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if len(oldJSON) > 0 {
		if err = json.Unmarshal(oldJSON, &histories); err != nil {
			return err
		}
	}
	if history.HistoryId == "" {
		history.HistoryId = bson.NewObjectId()
	}
	// Retain originals referenced by older versions even when the visible
	// version limit trims them, matching NoteContentHistoryService.AddHistory.
	attachments := map[bson.ObjectId]bool{}
	for _, a := range history.AttachmentRecords {
		attachments[a.AttachId] = true
	}
	for _, h := range histories {
		for _, a := range h.AttachmentRecords {
			if a.NoteId.Hex() == noteID && !attachments[a.AttachId] {
				history.AttachmentRecords = append(history.AttachmentRecords, a)
				attachments[a.AttachId] = true
			}
		}
	}
	if len(histories) > 19 {
		histories = histories[:19]
	}
	histories = append([]info.EachHistory{history}, histories...)
	// This writer uses SQL directly, so it must explicitly participate in the
	// same database retention/cleanup arbitration as ordinary note writes.
	if err = protectNoteImageReferences(ctx, tx, owner, map[string]interface{}{"content": content, "cover": cover, "histories": histories}); err != nil {
		return err
	}
	encoded, err := json.Marshal(histories)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO note_content_histories(id,user_id,histories) VALUES($1,$2,$3) ON CONFLICT(id) DO UPDATE SET histories=EXCLUDED.histories WHERE note_content_histories.user_id=EXCLUDED.user_id`, noteID, owner, string(encoded))
	return err
}

func protectNoteImageReferences(ctx context.Context, tx *sql.Tx, owner string, data interface{}) error {
	query, err := imageReferenceQuery(data)
	if err != nil || query == nil {
		return err
	}
	query["UserId"] = bson.ObjectIdHex(owner)
	where, args := buildPostgresWhere("files", query, 1)
	rows, err := tx.QueryContext(ctx, `SELECT id,upload_state FROM files WHERE `+where+` ORDER BY id FOR UPDATE`, args...)
	if err != nil {
		return err
	}
	var pending []string
	for rows.Next() {
		var id, state string
		if err = rows.Scan(&id, &state); err != nil {
			rows.Close()
			return err
		}
		switch state {
		case "", "retained":
		case "pending":
			pending = append(pending, id)
		default:
			rows.Close()
			return ai.ErrNoteChanged
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range pending {
		if _, err = tx.ExecContext(ctx, `UPDATE files SET upload_state='retained' WHERE id=$1 AND user_id=$2 AND upload_state='pending'`, id, owner); err != nil {
			return err
		}
	}
	return nil
}
