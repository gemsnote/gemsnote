package service

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/app/lea"
	"golang.org/x/crypto/bcrypt"
	"gopkg.in/mgo.v2/bson"
)

func TestNewAPITokenUsesFullRandomPayload(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 128; i++ {
		token, err := NewAPIToken()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || len(raw) != apiTokenBytes {
			t.Fatalf("invalid API token %q: bytes=%d err=%v", token, len(raw), err)
		}
		if seen[token] {
			t.Fatalf("duplicate API token generated: %q", token)
		}
		seen[token] = true
	}
}

func TestStoredSessionKeyHidesCredential(t *testing.T) {
	token, err := NewAPIToken()
	if err != nil {
		t.Fatal(err)
	}
	key := storedSessionKey(token)
	if key == token || len(key) == 0 {
		t.Fatalf("session key must not be the raw credential: %q", key)
	}
	if storedSessionKey(token) != key {
		t.Fatal("session key must be deterministic")
	}
	if storedSessionKey(key) == key {
		t.Fatal("a stored key must not be usable as a raw credential")
	}
	if storedSessionKey("") != "" {
		t.Fatal("empty credential must not map to a stored key")
	}
}

func TestSessionExpiredHonoursIdleAndAbsoluteLimits(t *testing.T) {
	now := time.Now()
	if !sessionExpired(time.Time{}, now, time.Hour, time.Hour) {
		t.Fatal("sessions without timestamps must be rejected")
	}
	if !sessionExpired(now.Add(-26*time.Hour), now.Add(-2*time.Hour), time.Hour, 48*time.Hour) {
		t.Fatal("idle session should expire")
	}
	if !sessionExpired(now.Add(-25*time.Hour), now, 24*time.Hour, 24*time.Hour) {
		t.Fatal("absolute lifetime should expire an active session")
	}
	if sessionExpired(now.Add(-time.Hour), now, 3*time.Hour, 24*time.Hour) {
		t.Fatal("fresh session should stay valid")
	}
}

func TestDummyLoginHashUsesCurrentBcryptCost(t *testing.T) {
	if cost, err := bcrypt.Cost([]byte(dummyLoginHash)); err != nil || cost != lea.BcryptCost {
		t.Fatalf("dummy bcrypt cost = %d, error = %v", cost, err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(dummyLoginHash), []byte("wrong-password")); err != bcrypt.ErrMismatchedHashAndPassword {
		t.Fatalf("dummy bcrypt hash failed to perform a normal comparison: %v", err)
	}
}

func TestPostgresSessionLifecycle(t *testing.T) {
	dsn := os.Getenv("GEMSNOTE_INTEGRATION_POSTGRES_URL")
	if dsn == "" {
		t.Skip("set GEMSNOTE_INTEGRATION_POSTGRES_URL to an isolated PostgreSQL database")
	}
	schemaDir, err := filepath.Abs("../../database")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEMSNOTE_DATABASE_DIR", schemaDir)
	t.Setenv("GEMSNOTE_DB_URL", dsn)
	db.Init(dsn, "")
	defer db.Close()

	sessions := &SessionService{}
	userID := bson.NewObjectId()
	user := info.User{UserId: userID, Email: userID.Hex() + "@session.test", Username: userID.Hex(), Flag: info.FlagAvailable, CreatedTime: time.Now()}
	if !db.Insert(db.Users, user) {
		t.Fatal("create session owner")
	}
	defer db.Delete(db.Users, bson.M{"_id": userID})
	defer sessions.ClearUserSessions(userID.Hex())

	oldID := bson.NewObjectId().Hex()
	if sessions.LoginTimesIsOver(oldID) || sessions.GetCaptcha(oldID) != "" || sessions.Find(oldID).Id != "" {
		t.Fatal("anonymous reads provisioned a session")
	}
	defer sessions.Clear(oldID)
	var workers sync.WaitGroup
	for range 6 {
		workers.Go(func() {
			if !sessions.IncrLoginTimes(oldID) {
				t.Error("record anonymous login failure")
			}
		})
	}
	workers.Wait()
	if !sessions.LoginTimesIsOver(oldID) || !sessions.SetCaptcha(oldID, "test-captcha") || sessions.GetCaptcha(oldID) != "test-captcha" {
		t.Fatal("anonymous login state did not persist")
	}

	newID, ok := sessions.RotateWebSession(oldID, userID.Hex())
	if !ok || newID == oldID || sessions.Find(oldID).Id != "" || !sessions.ValidateUserSession(newID, userID.Hex()) {
		t.Fatal("web login did not rotate and bind the session")
	}
	if sessions.FindUserId(newID) != "" {
		t.Fatal("browser session accepted by the API token validator")
	}
	token := bson.NewObjectId().Hex()
	if !sessions.SetUserId(token, userID.Hex()) || sessions.FindUserId(token) != userID.Hex() || sessions.ValidateUserSession(token, userID.Hex()) {
		t.Fatal("API token binding or validation failed")
	}

	now := time.Now()
	for _, fixture := range []struct {
		raw, kind  string
		owner      string
		age, idle  time.Duration
		shouldKeep bool
	}{
		{"anonymous-expired", db.AnonymousSessionKind, "", 2 * time.Hour, 2 * time.Hour, false},
		{"anonymous-legacy", db.LegacySessionKind, "", 2 * time.Hour, 2 * time.Hour, false},
		{"web-idle", db.WebSessionKind, userID.Hex(), 4 * time.Hour, 4 * time.Hour, false},
		{"web-absolute", db.WebSessionKind, userID.Hex(), 8 * 24 * time.Hour, time.Hour, false},
		{"api-current", db.APISessionKind, userID.Hex(), 8 * 24 * time.Hour, 4 * time.Hour, true},
		{"api-expired", db.APISessionKind, userID.Hex(), 91 * 24 * time.Hour, time.Hour, false},
		{"legacy-unknown-kind", db.LegacySessionKind, userID.Hex(), 8 * 24 * time.Hour, 4 * time.Hour, true},
	} {
		raw := fixture.raw + userID.Hex()
		defer sessions.Clear(raw)
		if !db.Insert(db.Sessions, info.Session{
			Id: bson.NewObjectId(), SessionId: storedSessionKey(raw), Kind: fixture.kind,
			UserId: fixture.owner, CreatedTime: now.Add(-fixture.age), UpdatedTime: now.Add(-fixture.idle),
		}) {
			t.Fatalf("store %s", fixture.raw)
		}
		if err := cleanupSessions(context.Background(), now); err != nil {
			t.Fatal(err)
		}
		if kept := sessions.Find(raw).Id != ""; kept != fixture.shouldKeep {
			t.Errorf("%s kept = %t, want %t", fixture.raw, kept, fixture.shouldKeep)
		}
	}
}

func TestPostgresLegacyLoginUpgradesPassword(t *testing.T) {
	dsn := os.Getenv("GEMSNOTE_INTEGRATION_POSTGRES_URL")
	if dsn == "" {
		t.Skip("set GEMSNOTE_INTEGRATION_POSTGRES_URL to an isolated PostgreSQL database")
	}
	schemaDir, err := filepath.Abs("../../database")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEMSNOTE_DATABASE_DIR", schemaDir)
	t.Setenv("GEMSNOTE_DB_URL", dsn)
	db.Init(dsn, "")
	defer db.Close()

	previous := userService
	userService = &UserService{}
	defer func() { userService = previous }()
	id := bson.NewObjectId()
	const password = "legacy-password"
	legacy := lea.Md5(password)
	if !db.Insert(db.Users, info.User{
		UserId: id, Username: id.Hex(), Email: id.Hex() + "@example.test",
		Pwd: legacy, Flag: info.FlagAvailable, CreatedTime: time.Now(),
	}) {
		t.Fatal("create legacy account")
	}
	defer db.Delete(db.Users, bson.M{"_id": id})
	auth := &AuthService{}
	if _, err := auth.Login(id.Hex(), "incorrect"); err == nil || userService.GetUser(id.Hex()).Pwd != legacy {
		t.Fatal("incorrect password changed the hash or authenticated")
	}
	user, err := auth.Login(id.Hex(), password)
	if err != nil {
		t.Fatal(err)
	}
	hash := userService.GetUser(id.Hex()).Pwd
	if cost, err := bcrypt.Cost([]byte(hash)); err != nil || cost != lea.BcryptCost || hash != user.Pwd {
		t.Fatalf("first successful login failed to persist bcrypt: cost=%d err=%v", cost, err)
	}
	if _, err := auth.Login(id.Hex(), password); err != nil || userService.GetUser(id.Hex()).Pwd != hash {
		t.Fatal("bcrypt login failed or rewrote the upgraded hash")
	}
}
