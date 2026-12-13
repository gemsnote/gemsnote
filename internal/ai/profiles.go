package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"gopkg.in/mgo.v2/bson"
)

const Schema = `CREATE TABLE IF NOT EXISTS ai_profiles (
 id CHAR(24) PRIMARY KEY, user_id CHAR(24) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 label TEXT NOT NULL, api_style TEXT NOT NULL, model TEXT NOT NULL, base_url TEXT NOT NULL,
 use_proxy BOOLEAN NOT NULL DEFAULT FALSE, reasoning TEXT NOT NULL DEFAULT '', context_limit INTEGER NOT NULL DEFAULT 32768,
 is_default BOOLEAN NOT NULL DEFAULT false, version BIGINT NOT NULL DEFAULT 1,
 encrypted_key TEXT NOT NULL, request_limits JSONB NOT NULL DEFAULT '{}', context_version BIGINT NOT NULL DEFAULT 0, created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
 CREATE INDEX IF NOT EXISTS idx_ai_profiles_user ON ai_profiles(user_id);
 CREATE UNIQUE INDEX IF NOT EXISTS idx_ai_profiles_default ON ai_profiles(user_id) WHERE is_default;`

const ProfileLimitsSchema = `ALTER TABLE ai_profiles ADD COLUMN IF NOT EXISTS request_limits JSONB NOT NULL DEFAULT '{}'; ALTER TABLE ai_profiles ADD COLUMN IF NOT EXISTS context_version BIGINT NOT NULL DEFAULT 0`

const ProfileProxySchema = `ALTER TABLE ai_profiles ADD COLUMN IF NOT EXISTS use_proxy BOOLEAN NOT NULL DEFAULT FALSE`

var (
	ErrProfile  = errors.New("aiInvalidProfile")
	ErrConflict = errors.New("aiProfileConflict")
)

// Profile is the public DTO. Ciphertext and plaintext credentials never enter
// this structure, including when listing profiles for their owner.
type Profile struct {
	ID             string        `json:"id"`
	Label          string        `json:"label"`
	APIStyle       string        `json:"apiStyle"`
	Model          string        `json:"model"`
	BaseURL        string        `json:"baseUrl"`
	UseProxy       *bool         `json:"useProxy"`
	Reasoning      string        `json:"reasoning"`
	ContextLimit   int           `json:"contextLimit"`
	Default        bool          `json:"default"`
	Version        int64         `json:"version"`
	HasKey         bool          `json:"hasKey"`
	Limits         ProfileLimits `json:"limits"`
	contextVersion int64
}

func (p Profile) usesProxy() bool { return p.UseProxy != nil && *p.UseProxy }

type Profiles struct {
	DB     *sql.DB
	Keys   Keyring
	Policy OutboundPolicy
	Limits Limits
	Admit  func(context.Context, string, Profile, string) (func(), error)
}

func (s Profiles) Delete(ctx context.Context, owner, id string, version int64) error {
	if !bson.IsObjectIdHex(owner) || !bson.IsObjectIdHex(id) || version < 1 {
		return ErrProfile
	}
	result, err := s.DB.ExecContext(ctx, `DELETE FROM ai_profiles WHERE user_id=$1 AND id=$2 AND version=$3`, owner, id, version)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrConflict
	}
	return nil
}

func (s Profiles) List(ctx context.Context, owner string) ([]Profile, error) {
	if !bson.IsObjectIdHex(owner) {
		return nil, ErrProfile
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,label,api_style,model,base_url,use_proxy,reasoning,context_limit,is_default,version,encrypted_key<>'',request_limits FROM ai_profiles WHERE user_id=$1 ORDER BY created_at,id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Profile{}
	for rows.Next() {
		var p Profile
		var raw []byte
		if err = rows.Scan(&p.ID, &p.Label, &p.APIStyle, &p.Model, &p.BaseURL, &p.UseProxy, &p.Reasoning, &p.ContextLimit, &p.Default, &p.Version, &p.HasKey, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &p.Limits); err != nil {
			return nil, err
		}
		p.Reasoning = canonicalReasoning(p.APIStyle, p.Reasoning)
		result = append(result, p)
	}
	return result, rows.Err()
}

// Save uses a per-account transaction lock to serialize default selection.
// A nil secret preserves the existing key; there is no credential read API.
func (s Profiles) Save(ctx context.Context, owner string, p Profile, secret *string) (Profile, error) {
	if !bson.IsObjectIdHex(owner) || strings.TrimSpace(p.Label) == "" || len(p.Label) > 100 || p.Model == "" || len(p.Model) > 200 || p.ContextLimit < 1024 || p.ContextLimit > 2000000 || len(p.Reasoning) > 32 || !p.Limits.Valid(p.ContextLimit) {
		return Profile{}, ErrProfile
	}
	if !supportedAPIStyle(p.APIStyle) {
		return Profile{}, ErrProfile
	}
	if normalizeReasoning(&p) != nil {
		return Profile{}, ErrProfile
	}
	if _, _, err := s.Policy.Validate(p.BaseURL); err != nil {
		return Profile{}, err
	}
	if p.usesProxy() && s.Policy.ModelProxy == nil {
		return Profile{}, ErrProxyNotConfigured
	}
	creating := p.ID == ""
	if creating {
		p.ID = bson.NewObjectId().Hex()
		p.Version = 0
		if p.UseProxy == nil {
			p.UseProxy = new(bool)
		}
	} else if !bson.IsObjectIdHex(p.ID) || p.Version < 1 {
		return Profile{}, ErrProfile
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Profile{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "ai:profiles:"+owner); err != nil {
		return Profile{}, err
	}
	ciphertext := ""
	p.contextVersion = p.Version + 1
	if !creating {
		var previous Profile
		err = tx.QueryRowContext(ctx, `SELECT encrypted_key,model,api_style,base_url,use_proxy,reasoning,CASE WHEN context_version=0 THEN version ELSE context_version END FROM ai_profiles WHERE user_id=$1 AND id=$2 AND version=$3 FOR UPDATE`, owner, p.ID, p.Version).Scan(&ciphertext, &previous.Model, &previous.APIStyle, &previous.BaseURL, &previous.UseProxy, &previous.Reasoning, &previous.contextVersion)
		if err == sql.ErrNoRows {
			return Profile{}, ErrConflict
		}
		if err != nil {
			return Profile{}, err
		}
		// Older clients omit the proxy choice when editing a profile.
		if p.UseProxy == nil {
			p.UseProxy = previous.UseProxy
		}
		if secret == nil && p.Model == previous.Model && p.APIStyle == previous.APIStyle && p.BaseURL == previous.BaseURL && p.Reasoning == canonicalReasoning(previous.APIStyle, previous.Reasoning) {
			p.contextVersion = previous.contextVersion
		}
	}
	if secret != nil {
		ciphertext, err = s.Keys.Encrypt(owner, p.ID, *secret)
		if err != nil {
			return Profile{}, err
		}
	}
	if ciphertext == "" {
		return Profile{}, ErrCredentials
	}
	if p.Default {
		if _, err = tx.ExecContext(ctx, `UPDATE ai_profiles SET is_default=false,context_version=CASE WHEN context_version=0 THEN version ELSE context_version END,version=version+1,updated_at=now() WHERE user_id=$1 AND id<>$2 AND is_default`, owner, p.ID); err != nil {
			return Profile{}, err
		}
	}
	if creating {
		raw, _ := json.Marshal(p.Limits)
		_, err = tx.ExecContext(ctx, `INSERT INTO ai_profiles(id,user_id,label,api_style,model,base_url,reasoning,context_limit,is_default,encrypted_key,request_limits,context_version,use_proxy) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, p.ID, owner, p.Label, p.APIStyle, p.Model, p.BaseURL, p.Reasoning, p.ContextLimit, p.Default, ciphertext, string(raw), p.contextVersion, p.usesProxy())
	} else {
		raw, _ := json.Marshal(p.Limits)
		_, err = tx.ExecContext(ctx, `UPDATE ai_profiles SET label=$3,api_style=$4,model=$5,base_url=$6,reasoning=$7,context_limit=$8,is_default=$9,encrypted_key=$10,request_limits=$11,context_version=$12,use_proxy=$13,version=version+1,updated_at=now() WHERE user_id=$1 AND id=$2`, owner, p.ID, p.Label, p.APIStyle, p.Model, p.BaseURL, p.Reasoning, p.ContextLimit, p.Default, ciphertext, string(raw), p.contextVersion, p.usesProxy())
	}
	if err != nil {
		return Profile{}, err
	}
	if err = tx.Commit(); err != nil {
		return Profile{}, err
	}
	p.Version++
	p.HasKey = true
	return p, nil
}
