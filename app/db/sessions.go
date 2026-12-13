package db

import (
	"context"
	"time"

	"github.com/gemsnote/gemsnote/app/info"
	"gopkg.in/mgo.v2/bson"
)

const (
	LegacySessionKind    = "legacy"
	AnonymousSessionKind = "anonymous"
	WebSessionKind       = "web"
	APISessionKind       = "api"
)

// RecordAnonymousSession provisions a row only when storing login failures or
// a captcha. The upsert also keeps concurrent failure increments atomic.
func RecordAnonymousSession(sessionID string, captcha *string) bool {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok || sessionID == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := p.db.ExecContext(ctx, `
		INSERT INTO sessions(id,session_id,kind,login_times,captcha)
		VALUES ($1,$2,'anonymous',CASE WHEN $3::text IS NULL THEN 1 ELSE 0 END,COALESCE($3,''))
		ON CONFLICT (session_id) DO UPDATE SET
			kind='anonymous', updated_time=CURRENT_TIMESTAMP,
			login_times=CASE WHEN $3 IS NULL THEN LEAST(sessions.login_times,6)+1 ELSE sessions.login_times END,
			captcha=COALESCE($3,sessions.captcha)
		WHERE sessions.user_id='' AND sessions.kind IN ('legacy','anonymous')`,
		bson.NewObjectId().Hex(), sessionID, captcha)
	if err != nil {
		return false
	}
	count, err := result.RowsAffected()
	return err == nil && count == 1
}

// BindUserSession serializes with account disabling. Browser authentication
// commits the new row and revocation of its predecessor in one transaction.
func BindUserSession(sessionID, userID, kind, oldID string) bool {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok || sessionID == "" || !bson.IsObjectIdHex(userID) || (kind != WebSessionKind && kind != APISessionKind) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, userAdministrationLock); err != nil {
		return false
	}
	user := info.User{UserId: bson.ObjectIdHex(userID)}
	if err = tx.QueryRowContext(ctx, "SELECT flag FROM users WHERE id=$1", user.UserId.Hex()).Scan(&user.Flag); err != nil || !user.Available() {
		return false
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO sessions(id,session_id,user_id,kind) VALUES ($1,$2,$3,$4)",
		bson.NewObjectId().Hex(), sessionID, user.UserId.Hex(), kind); err != nil {
		return false
	}
	if oldID != "" {
		if _, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE session_id=$1 AND kind IN ('anonymous','web','legacy')", oldID); err != nil {
			return false
		}
	}
	return tx.Commit() == nil
}

func DeleteExpiredSessions(ctx context.Context, kind string, idleBefore, absoluteBefore, anonymousBefore time.Time) error {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return nil
	}
	const batchSize = 1000
	for range 10 {
		result, err := p.db.ExecContext(ctx, `
			WITH expired AS (
				SELECT id FROM sessions WHERE kind=$1 AND
					(created_time<$2 OR updated_time<$3 OR ($1='legacy' AND user_id='' AND updated_time<$4))
				LIMIT $5 FOR UPDATE SKIP LOCKED
			)
			DELETE FROM sessions USING expired WHERE sessions.id=expired.id`,
			kind, absoluteBefore, idleBefore, anonymousBefore, batchSize)
		if err != nil {
			return err
		}
		deleted, err := result.RowsAffected()
		if err != nil || deleted < batchSize {
			return err
		}
	}
	return nil
}
