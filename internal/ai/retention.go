package ai

import (
	"context"
	"time"
)

// Prune removes conversation payloads after 30 inactive days while keeping
// request digests and execution tombstones to prevent replaying old writes.
// It shares the account transaction lock with task creation and approval.
func (s Tasks) Prune(ctx context.Context) error {
	cutoff := time.Now().Add(-30 * 24 * time.Hour)
	rows, err := s.DB.QueryContext(ctx, `SELECT s.id,s.user_id FROM ai_sessions s WHERE s.deleted_at IS NULL AND s.created_at<$1 AND NOT EXISTS(SELECT 1 FROM ai_runs r WHERE r.session_id=s.id AND (r.updated_at>=$1 OR r.status IN ('queued','running','awaiting_approval'))) ORDER BY s.created_at LIMIT 50`, cutoff)
	if err != nil {
		return err
	}
	type candidate struct{ id, owner string }
	items := []candidate{}
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.id, &c.owner); err != nil {
			rows.Close()
			return err
		}
		items = append(items, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, item := range items {
		tx, err := taskTransaction(ctx, s.DB, item.owner, false)
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE ai_sessions s SET deleted_at=now() WHERE s.id=$1 AND s.user_id=$2 AND s.deleted_at IS NULL AND s.created_at<$3 AND NOT EXISTS(SELECT 1 FROM ai_runs r WHERE r.session_id=s.id AND (r.updated_at>=$3 OR r.status IN ('queued','running','awaiting_approval')))`, item.id, item.owner, cutoff)
		if err != nil {
			tx.Rollback()
			return err
		}
		count, _ := result.RowsAffected()
		if count > 0 {
			_, err = tx.ExecContext(ctx, `UPDATE ai_runs SET message='',answer='',snapshot='{}',proposal=NULL WHERE session_id=$1 AND user_id=$2`, item.id, item.owner)
			if err == nil {
				_, err = tx.ExecContext(ctx, `INSERT INTO ai_event_deletions(run_id) SELECT id FROM ai_runs WHERE session_id=$1 AND user_id=$2 ON CONFLICT DO NOTHING`, item.id, item.owner)
			}
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if count > 0 {
			if _, err = tx.ExecContext(ctx, `DELETE FROM ai_context_references WHERE session_id=$1`, item.id); err != nil {
				tx.Rollback()
				return err
			}
		}
		if count > 0 {
			if _, err = tx.ExecContext(ctx, `UPDATE ai_session_handoffs SET summary='',include_content=false WHERE session_id=$1`, item.id); err != nil {
				tx.Rollback()
				return err
			}
			if _, err = tx.ExecContext(ctx, `DELETE FROM ai_handoff_references WHERE session_id=$1`, item.id); err != nil {
				tx.Rollback()
				return err
			}
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
