package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	// . "github.com/gemsnote/gemsnote/app/lea"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
	"strings"
	"time"
	//	"strings"
)

const apiTokenBytes = 32

const defaultAPITokenIdleExpiry = 30 * 24 * time.Hour
const defaultAPITokenAbsoluteExpiry = 90 * 24 * time.Hour
const defaultWebSessionIdleExpiry = 3 * time.Hour
const defaultWebSessionAbsoluteExpiry = 7 * 24 * time.Hour

// storedSessionKey keeps the credential out of the database. A leaked dump
// must not hand an attacker usable web sessions or API tokens.
func storedSessionKey(raw string) string {
	if raw == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(raw))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func configuredDuration(name string, fallback time.Duration) time.Duration {
	if revel.Config == nil {
		return fallback
	}
	raw := strings.TrimSpace(revel.Config.StringDefault(name, fallback.String()))
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func sessionExpired(created, updated time.Time, idle, absolute time.Duration) bool {
	now := time.Now()
	if created.IsZero() || updated.IsZero() {
		return true
	}
	return now.Sub(updated) > idle || now.Sub(created) > absolute
}

// NewAPIToken returns a 256-bit opaque credential. API tokens intentionally
// remain server-side sessions so they can be revoked immediately; their value
// must not encode timestamps, user IDs, machine IDs or counters.
func NewAPIToken() (string, error) {
	raw := make([]byte, apiTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

type SessionService struct{}

func (this *SessionService) Clear(sessionID string) bool {
	return sessionID != "" && db.Delete(db.Sessions, bson.M{"SessionId": storedSessionKey(sessionID)})
}

func (this *SessionService) ClearUserSessions(userID string) bool {
	return userID != "" && db.DeleteAll(db.Sessions, bson.M{"UserId": userID})
}

// Find reads a session without provisioning storage for a visitor.
func (this *SessionService) Find(sessionID string) info.Session {
	var session info.Session
	if sessionID != "" {
		db.GetByQ(db.Sessions, bson.M{"SessionId": storedSessionKey(sessionID)}, &session)
	}
	return session
}

func (this *SessionService) LoginTimesIsOver(sessionID string) bool {
	return this.Find(sessionID).LoginTimes > 5
}

func (this *SessionService) IncrLoginTimes(sessionID string) bool {
	return db.RecordAnonymousSession(storedSessionKey(sessionID), nil)
}

func (this *SessionService) GetCaptcha(sessionID string) string {
	return this.Find(sessionID).Captcha
}

func (this *SessionService) SetCaptcha(sessionID, captcha string) bool {
	return db.RecordAnonymousSession(storedSessionKey(sessionID), &captcha)
}

func (this *SessionService) ValidateUserSession(sessionID, userID string) bool {
	if userID == "" {
		return false
	}
	session := this.Find(sessionID)
	return session.UserId == userID && validateSession(session, db.WebSessionKind, webSessionExpiry())
}

func (this *SessionService) GetUserId(token string) string {
	return this.FindUserId(token)
}

func (this *SessionService) FindUserId(token string) string {
	session := this.Find(token)
	if validateSession(session, db.APISessionKind, apiSessionExpiry()) {
		return session.UserId
	}
	return ""
}

type sessionExpiry struct {
	idle, absolute time.Duration
}

func webSessionExpiry() sessionExpiry {
	return sessionExpiry{
		configuredDuration("session.expires", defaultWebSessionIdleExpiry),
		configuredDuration("session.absolute.expires", defaultWebSessionAbsoluteExpiry),
	}
}

func apiSessionExpiry() sessionExpiry {
	return sessionExpiry{
		configuredDuration("api.token.expires", defaultAPITokenIdleExpiry),
		configuredDuration("api.token.absolute.expires", defaultAPITokenAbsoluteExpiry),
	}
}

func validateSession(session info.Session, kind string, expiry sessionExpiry) bool {
	if session.Id == "" || session.UserId == "" || (session.Kind != kind && session.Kind != db.LegacySessionKind) ||
		sessionExpired(session.CreatedTime, session.UpdatedTime, expiry.idle, expiry.absolute) ||
		!db.UserAvailable(session.UserId) {
		return false
	}

	now := time.Now()
	return db.UpdateByQMap(db.Sessions, bson.M{
		"_id": session.Id, "UserId": session.UserId,
		"Kind":        bson.M{"$in": []string{kind, db.LegacySessionKind}},
		"CreatedTime": bson.M{"$gte": now.Add(-expiry.absolute)},
		"UpdatedTime": bson.M{"$gte": now.Add(-expiry.idle)},
	}, bson.M{"Kind": kind, "UpdatedTime": now})
}

func (this *SessionService) SetUserId(token, userID string) bool {
	return db.BindUserSession(storedSessionKey(token), userID, db.APISessionKind, "")
}

// RotateWebSession persists the new identity and removes the old row together.
func (this *SessionService) RotateWebSession(oldID, userID string) (string, bool) {
	newID, err := NewAPIToken()
	if err != nil || !db.BindUserSession(storedSessionKey(newID), userID, db.WebSessionKind, storedSessionKey(oldID)) {
		return "", false
	}
	return newID, true
}

func StartSessionCleanup() {
	ctx, stop := context.WithCancel(context.Background())
	revel.OnAppStop(stop)
	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for {
			job, cancel := context.WithTimeout(ctx, time.Minute)
			err := cleanupSessions(job, time.Now())
			cancel()
			if err != nil && ctx.Err() == nil {
				revel.AppLog.Warn("Session cleanup failed")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func cleanupSessions(ctx context.Context, now time.Time) error {
	web, api := webSessionExpiry(), apiSessionExpiry()
	// Old authenticated rows share a hash format. Preserve them through
	// the larger limits until their first successful use identifies the kind.
	legacy := sessionExpiry{max(web.idle, api.idle), max(web.absolute, api.absolute)}
	for _, item := range []struct {
		kind string
		sessionExpiry
	}{
		{db.AnonymousSessionKind, sessionExpiry{time.Hour, web.absolute}},
		{db.WebSessionKind, web},
		{db.APISessionKind, api},
		{db.LegacySessionKind, legacy},
	} {
		if err := db.DeleteExpiredSessions(ctx, item.kind, now.Add(-item.idle), now.Add(-item.absolute), now.Add(-time.Hour)); err != nil {
			return err
		}
	}
	return nil
}
