package ai

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/lib/pq"
	"gopkg.in/mgo.v2/bson"
)

// This test uses only the disposable instance explicitly reserved for AI tests.
func TestProfilesPostgres(t *testing.T) {
	const dsn = "postgres://ai_test:ai_test@127.0.0.1:16432/ai_test?sslmode=disable"
	if os.Getenv("GEMSNOTE_AI_TEST_POSTGRES") != dsn {
		t.Skip("requires isolated AI PostgreSQL on port 16432")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	schema := "ai_test_" + bson.NewObjectId().Hex()
	if _, err = db.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	defer db.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
	if _, err = db.Exec(`SET search_path TO ` + schema + `;CREATE TABLE users(id CHAR(24) PRIMARY KEY);` + Schema); err != nil {
		t.Fatal(err)
	}
	owner, other := bson.NewObjectId().Hex(), bson.NewObjectId().Hex()
	if _, err = db.Exec(`INSERT INTO users(id) VALUES($1),($2)`, owner, other); err != nil {
		t.Fatal(err)
	}
	s := Profiles{DB: db, Keys: Keyring{Active: "v1", Keys: map[string][]byte{"v1": bytes.Repeat([]byte{7}, 32)}}, Policy: OutboundPolicy{Origins: []string{"https://models.example"}}}
	ctx := context.Background()
	secret := "test-key"
	p, err := s.Save(ctx, owner, Profile{Label: "test", APIStyle: "openai-chat", Model: "configured-model", BaseURL: "https://models.example/v1", ContextLimit: 32768, Default: true}, &secret)
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != 1 || !p.HasKey {
		t.Fatal("invalid created profile")
	}
	if rows, err := s.List(ctx, other); err != nil || len(rows) != 0 {
		t.Fatal("cross-account list", err)
	}
	if _, err = s.Save(ctx, other, p, nil); err != ErrConflict {
		t.Fatal("cross-account update", err)
	}
	if err = s.Delete(ctx, other, p.ID, p.Version); err != ErrConflict {
		t.Fatal("cross-account delete", err)
	}
	bound := withProviderRun(ctx, owner, bson.NewObjectId().Hex())
	beforePolicyEdit := continuationBinding(bound, p, secret)
	p.Limits = ProfileLimits{DailyRequests: 2500, ConcurrentRequests: 20, MaxRounds: 200, TimeoutSeconds: 900, MaxOutputTokens: 8192}
	updated, err := s.Save(ctx, owner, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if beforePolicyEdit != continuationBinding(bound, updated, secret) {
		t.Fatal("a quota edit invalidated unchanged provider context")
	}
	if rows, err := s.List(ctx, owner); err != nil || len(rows) != 1 || rows[0].Limits != p.Limits {
		t.Fatal("profile quota round trip", err)
	}
	if _, err = s.Save(ctx, owner, p, nil); err != ErrConflict {
		t.Fatal("stale update accepted", err)
	}
	var ciphertext string
	if err = db.QueryRow(`SELECT encrypted_key FROM ai_profiles WHERE id=$1`, p.ID).Scan(&ciphertext); err != nil {
		t.Fatal(err)
	}
	if plaintext, err := s.Keys.Decrypt(owner, p.ID, ciphertext); err != nil || plaintext != secret {
		t.Fatal("credential lost", err)
	}
	second := p
	second.ID = ""
	second.Label = "second"
	second.APIStyle = "anthropic-messages"
	second.Reasoning = "off"
	if _, err = s.Save(ctx, owner, second, &secret); err != nil {
		t.Fatal(err)
	}
	reasoning := p
	reasoning.ID = ""
	reasoning.Default = false
	reasoning.Model = "gpt-5.4"
	reasoning.Reasoning = "high"
	saved, err := s.Save(ctx, owner, reasoning, &secret)
	if err != nil || saved.Reasoning != "high" {
		t.Fatal("documented reasoning was not saved", err)
	}
	reasoning.ID = ""
	reasoning.Model = "unverified-model"
	if _, err := s.Save(ctx, owner, reasoning, &secret); err != ErrProfile {
		t.Fatal("unverified reasoning accepted", err)
	}
	var count int
	if err = db.QueryRow(`SELECT count(*) FROM ai_profiles WHERE user_id=$1 AND is_default`, owner).Scan(&count); err != nil || count != 1 {
		t.Fatal("multiple defaults", err)
	}
	if err = s.Delete(ctx, owner, p.ID, updated.Version); err != ErrConflict {
		t.Fatal("default switch did not invalidate stale version", err)
	}
}
