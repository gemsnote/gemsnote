package ai

import (
	"context"
	"database/sql"

	"github.com/gemsnote/gemsnote/internal/notefiles"
)

// AttachmentError identifies an authorized source attachment without exposing
// its filesystem path in HTTP errors or client logs.
type AttachmentError struct {
	ID  string
	Err error
}

func (e *AttachmentError) Error() string { return e.Err.Error() }
func (e *AttachmentError) Unwrap() error { return e.Err }

// Receipts deliberately have no cascading FK: cleanup must survive deletion
// of a run or account. Committing attachment records consumes their receipts
// in the very same approval transaction, so GC never removes committed files.
const CopyFileSchema = `CREATE TABLE IF NOT EXISTS ai_file_copies (
 id CHAR(24) PRIMARY KEY,user_id CHAR(24) NOT NULL,run_id CHAR(24) NOT NULL,note_id CHAR(24) NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS idx_ai_file_copies_age ON ai_file_copies(created_at);`

// ReserveCopyFiles persists recovery receipts before the approval transaction
// starts writing filesystem data. It rechecks the persisted proposal; a race
// with cancellation leaves only unused receipts, never an unapproved note.
func (s Tasks) ReserveCopyFiles(ctx context.Context, owner, id, proposalDigest string) error {
	if !validIDs(owner, id) || len(proposalDigest) != 64 {
		return ErrTask
	}
	tx, err := taskTx(ctx, s.DB, owner)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := scanRun(tx.QueryRowContext(ctx, `SELECT `+runColumns+` FROM ai_runs r WHERE r.id=$1 AND r.user_id=$2 FOR UPDATE`, id, owner))
	if err != nil {
		return err
	}
	if r.ProposalDigest != proposalDigest {
		return ErrTaskConflict
	}
	if r.Status == "completed" && r.ProposalStatus == "approved" {
		return nil
	}
	if err = validatePendingProposal(ctx, tx, owner, r); err != nil {
		return err
	}
	if r.Proposal.Transfer == nil || r.Proposal.Transfer.Operation != "copy" {
		return ErrTask
	}
	for _, a := range r.Proposal.Transfer.Attachments {
		result, err := tx.ExecContext(ctx, `INSERT INTO ai_file_copies(id,user_id,run_id,note_id) VALUES($1,$2,$3,$4) ON CONFLICT(id) DO UPDATE SET created_at=ai_file_copies.created_at WHERE ai_file_copies.user_id=EXCLUDED.user_id AND ai_file_copies.run_id=EXCLUDED.run_id AND ai_file_copies.note_id=EXCLUDED.note_id`, a.ResultID, owner, id, r.Proposal.Transfer.ResultNoteID)
		if err != nil {
			return err
		}
		count, _ := result.RowsAffected()
		if count != 1 {
			return ErrTaskConflict
		}
	}
	return tx.Commit()
}

// CleanupCopyFiles only invokes remove for uncommitted receipts older than a
// day, under the same account advisory lock as approval. It is safe to retry
// after a lost SQL response or after removing a file but losing the DB commit.
func (s Tasks) CleanupCopyFiles(ctx context.Context, remove func(owner, id string) error) error {
	if remove == nil {
		return ErrTask
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,user_id FROM ai_file_copies WHERE created_at<now()-interval '24 hours' ORDER BY created_at,id LIMIT 100`)
	if err != nil {
		return err
	}
	type receipt struct{ id, owner string }
	var candidates []receipt
	for rows.Next() {
		var r receipt
		if err = rows.Scan(&r.id, &r.owner); err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, r := range candidates {
		if err = ctx.Err(); err != nil {
			return err
		}
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err = cleanupCopyReceipt(ctx, tx, r.owner, r.id, remove); err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func cleanupCopyReceipt(ctx context.Context, tx *sql.Tx, owner, id string, remove func(string, string) error) error {
	stored, err := notefiles.CopyPath(owner, id)
	if err != nil {
		return ErrTask
	}
	var locked bool
	if err = tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended($1,0))`, "ai:tasks:"+owner).Scan(&locked); err != nil || !locked {
		return err
	}
	var noteID string
	err = tx.QueryRowContext(ctx, `SELECT note_id FROM ai_file_copies WHERE id=$1 AND user_id=$2 AND created_at<now()-interval '24 hours' FOR UPDATE`, id, owner).Scan(&noteID)
	if err == sql.ErrNoRows {
		return nil // another replica consumed or cleaned this receipt
	}
	if err != nil {
		return err
	}
	// A defensive reference check also protects restored or manually repaired
	// databases. History is bounded to the receipt's result note, not a scan of
	// every account's full note contents.
	var referenced bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM attachs WHERE id=$1 OR path=$2) OR EXISTS(
 SELECT 1 FROM note_content_histories h
 CROSS JOIN LATERAL jsonb_array_elements(h.histories) v
 CROSS JOIN LATERAL jsonb_array_elements(COALESCE(v->'AttachmentRecords','[]'::jsonb)) a
 WHERE h.id=$3 AND h.user_id=$4 AND a->>'Path'=$2)`, id, stored, noteID, owner).Scan(&referenced)
	if err != nil {
		return err
	}
	if !referenced {
		if err = remove(owner, id); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM ai_file_copies WHERE id=$1 AND user_id=$2`, id, owner)
	return err
}
