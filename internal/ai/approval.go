package ai

import (
	"context"
	"database/sql"
)

// NoteWriter is supplied by the application business layer. It must perform
// every note/history/index mutation on this transaction and return the new USN.
type NoteWriter func(context.Context, *sql.Tx, string, NoteSnapshot, Proposal) (int, error)

func (s Tasks) Approve(ctx context.Context, owner, id, proposalDigest string, write NoteWriter) (Run, error) {
	if !validIDs(owner, id) || len(proposalDigest) != 64 || write == nil {
		return Run{}, ErrTask
	}
	tx, err := taskTx(ctx, s.DB, owner)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	r, err := scanRun(tx.QueryRowContext(ctx, `SELECT `+runColumns+` FROM ai_runs r WHERE r.id=$1 AND r.user_id=$2 FOR UPDATE`, id, owner))
	if err != nil {
		return Run{}, err
	}
	if r.ProposalDigest != proposalDigest {
		return Run{}, ErrTaskConflict
	}
	if r.ProposalStatus == "approved" && r.Status == "completed" {
		return s.getInTx(ctx, tx, owner, id)
	}
	if err = validatePendingProposal(ctx, tx, owner, r); err != nil {
		return Run{}, err
	}
	resultNoteID := r.NoteID
	if r.Proposal.Transfer != nil {
		resultNoteID = r.Proposal.Transfer.ResultNoteID
	}
	usn, err := write(ctx, tx, owner, r.Snapshot, *r.Proposal)
	if err != nil {
		return Run{}, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE ai_runs SET status='completed',proposal_status='approved',result_usn=$3,result_note_id=$4,updated_at=now() WHERE id=$1 AND user_id=$2`, id, owner, usn, resultNoteID)
	if err != nil {
		return Run{}, err
	}
	result, err := s.getInTx(ctx, tx, owner, id)
	if err != nil {
		return Run{}, err
	}
	if err = tx.Commit(); err != nil {
		return Run{}, err
	}
	return result, nil
}

func validatePendingProposal(ctx context.Context, tx *sql.Tx, owner string, r Run) error {
	if r.Status != "awaiting_approval" || r.ProposalStatus != "pending" || r.Proposal == nil {
		return ErrTaskConflict
	}
	var profileID string
	err := tx.QueryRowContext(ctx, `SELECT p.id FROM ai_sessions s JOIN ai_profiles p ON p.id=s.profile_id AND p.user_id=s.user_id AND p.version=s.profile_version WHERE s.id=$1 AND s.user_id=$2 AND s.deleted_at IS NULL AND $3::timestamptz>now() FOR SHARE OF s,p`, r.SessionID, owner, r.ProposalExpires).Scan(&profileID)
	if err == sql.ErrNoRows {
		return ErrTaskConflict
	}
	if err != nil {
		return err
	}
	scope, err := lockScope(ctx, tx, owner, r.SessionID)
	if err != nil {
		return err
	}
	if err = validateRunReferences(ctx, tx, owner, r.ID); err != nil {
		return err
	}
	if r.Proposal.Transfer != nil {
		if len(r.Proposal.RichTextEdits) > 0 || len(r.Proposal.RichTextChanges) > 0 {
			return ErrTask
		}
		return validateTransfer(ctx, tx, owner, r, scope, *r.Proposal.Transfer)
	}
	if len(r.Proposal.RichTextEdits) > 0 {
		var included bool
		if err := tx.QueryRowContext(ctx, `SELECT include_content FROM ai_runs WHERE id=$1 AND user_id=$2`, r.ID, owner).Scan(&included); err != nil {
			return err
		}
		if !included {
			return ErrTask
		}
	}
	if err := ValidateRichTextProposal(r.Snapshot, *r.Proposal); err != nil {
		return err
	}
	return validateSelectionProposal(r.Snapshot, *r.Proposal, scope.Selection)
}

func (s Tasks) getInTx(ctx context.Context, tx *sql.Tx, owner, id string) (Run, error) {
	return scanRun(tx.QueryRowContext(ctx, `SELECT `+runColumns+` FROM ai_runs r JOIN ai_sessions s ON s.id=r.session_id JOIN notes n ON n.id=r.note_id AND n.user_id=r.user_id WHERE r.id=$1 AND r.user_id=$2 AND s.deleted_at IS NULL AND NOT n.is_deleted AND NOT n.is_trash AND `+authorizedScopeSQL, id, owner))
}
