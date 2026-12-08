// Package mcp implements the account-isolated remote MCP gateway. It does not
// run an agent, execute local programs, or accept destinations from tool calls.
package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"gopkg.in/mgo.v2/bson"
)

var (
	ErrTestRequired = errors.New("mcpTestRequired")
	ErrInvalid      = errors.New("mcpInvalidRequest")
	ErrUnavailable  = errors.New("mcpUnavailable")
	ErrNotFound     = errors.New("mcpNotFound")
	ErrConflict     = errors.New("mcpConfigurationChanged")
	ErrCredentials  = errors.New("mcpCredentialsUnavailable")
	ErrRemote       = errors.New("mcpRemoteUnavailable")
	ErrLimit        = errors.New("mcpLimitExceeded")
	ErrDenied       = errors.New("mcpToolNotAllowed")
	ErrSchema       = errors.New("mcpInvalidArguments")
)

const MaxResponseBytes = 1 << 20
const MaxCredentialBytes = 16 << 10
const MaxTools = 256
const MaxValidationWork = 65536
const DefaultTimeout = 30 * time.Second
const ResultRetention = 15 * time.Minute

// Service is the non-sensitive API representation. Ciphertext is never part of
// a DTO; even administrators can only replace or clear a credential.
type Service struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	Description       string     `json:"description"`
	Mode              string     `json:"mode"`
	Endpoint          string     `json:"endpoint,omitempty"`
	Auth              string     `json:"auth"`
	Header            string     `json:"header,omitempty"`
	CredentialLabel   string     `json:"credentialLabel"`
	CredentialHelp    string     `json:"credentialHelp"`
	Enabled           bool       `json:"enabled"`
	Configured        bool       `json:"configured"`
	Version           int64      `json:"version"`
	AuthVersion       int64      `json:"authVersion"`
	CredentialVersion int64      `json:"credentialVersion"`
	PolicyVersion     int64      `json:"policyVersion"`
	TimeoutSeconds    int        `json:"timeoutSeconds"`
	Concurrency       int        `json:"concurrency"`
	DailyCalls        int        `json:"dailyCalls"`
	LastCheckStatus   string     `json:"lastCheckStatus"`
	LastCheckedAt     *time.Time `json:"lastCheckedAt,omitempty"`
}

// Zero means inherit the operator default. Administrators may shorten the
// timeout but cannot exceed the gateway's hard execution budget.
func (s Service) Timeout() time.Duration {
	if s.TimeoutSeconds >= 5 && s.TimeoutSeconds <= int(DefaultTimeout/time.Second) {
		return time.Duration(s.TimeoutSeconds) * time.Second
	}
	return DefaultTimeout
}

type ServiceInput struct {
	TestToken string `json:"testToken,omitempty"`
	TestOwner string `json:"-"`
	Service
	Credential      *string `json:"credential,omitempty"`
	ClearCredential bool    `json:"clearCredential"`
}

type Connection struct {
	Service         Service `json:"service"`
	Selected        bool    `json:"selected"` // Saved preference, including globally disabled bindings.
	Enabled         bool    `json:"enabled"`
	HasCredential   bool    `json:"hasCredential"`
	NeedsCredential bool    `json:"needsCredential"`
}

type ConnectionInput struct {
	Version    int64   `json:"version"`
	Enabled    bool    `json:"enabled"`
	Credential *string `json:"credential,omitempty"`
}

type ToolPolicy struct {
	Name         string `json:"name"`
	Allowed      bool   `json:"allowed"`
	Risk         string `json:"risk"` // read, write, unknown; remote annotations are untrusted.
	SchemaDigest string `json:"schemaDigest"`
}

type Tool struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	SchemaDigest string          `json:"schemaDigest"`
	Risk         string          `json:"risk"`
	ServiceID    string          `json:"serviceId"`
	ServiceName  string          `json:"serviceName"`
	Identity     string          `json:"identity"`
	Revision     string          `json:"revision"`
}

type CallInput struct {
	ID        string          `json:"id"`
	ServiceID string          `json:"serviceId"`
	Tool      string          `json:"tool"`
	Revision  string          `json:"revision"`
	Arguments json.RawMessage `json:"arguments"`
}

type Result struct {
	Text       string          `json:"text"`
	Structured json.RawMessage `json:"structured,omitempty"`
	IsError    bool            `json:"isError"`
	Truncated  bool            `json:"truncated"`
}

type Receipt struct {
	ID        string    `json:"id"`
	ServiceID string    `json:"serviceId"`
	Tool      string    `json:"tool"`
	Status    string    `json:"status"` // running, completed, unknown. Unknown is never retried.
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	Result    *Result   `json:"result,omitempty"`
}

func validID(id string) bool { return bson.IsObjectIdHex(id) && id == strings.ToLower(id) }

func validSecret(secret string) bool {
	if secret == "" || len(secret) > MaxCredentialBytes {
		return false
	}
	for _, r := range secret {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func validateService(s ServiceInput) error {
	if s.TimeoutSeconds != 0 && (s.TimeoutSeconds < 5 || s.TimeoutSeconds > int(DefaultTimeout/time.Second)) || s.Concurrency < 0 || s.Concurrency > 128 || s.DailyCalls < 0 || s.DailyCalls > 1000000 {
		return ErrInvalid
	}
	if strings.TrimSpace(s.Name) == "" || len(s.Name) > 120 || len(s.Description) > 2000 || len(s.CredentialLabel) > 120 || len(s.CredentialHelp) > 2000 {
		return ErrInvalid
	}
	if s.Mode != "public" && s.Mode != "personal" {
		return ErrInvalid
	}
	if s.Auth != "none" && s.Auth != "bearer" && s.Auth != "header" {
		return ErrInvalid
	}
	if s.Mode == "personal" && (s.Auth == "none" || s.Credential != nil || s.ClearCredential) {
		return ErrInvalid
	}
	if s.Credential != nil && (!validSecret(*s.Credential) || s.ClearCredential || s.Auth == "none") {
		return ErrInvalid
	}
	if s.Auth == "header" {
		h := http.CanonicalHeaderKey(s.Header)
		if len(h) < 1 || len(h) > 80 {
			return ErrInvalid
		}
		for _, c := range h {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return ErrInvalid
			}
		}
		switch strings.ToLower(h) {
		case "host", "authorization", "cookie", "set-cookie", "connection", "accept", "content-type", "content-length", "transfer-encoding", "proxy-authorization", "origin", "referer", "user-agent", "upgrade", "keep-alive", "te", "trailer", "forwarded", "range", "expect", "date", "cache-control", "pragma":
			return ErrInvalid
		}
		lower := strings.ToLower(h)
		if strings.HasPrefix(lower, "mcp-") || strings.HasPrefix(lower, "sec-") || strings.HasPrefix(lower, "proxy-") || strings.HasPrefix(lower, "x-forwarded-") || strings.HasPrefix(lower, "x-http-method") || strings.HasPrefix(lower, "content-") || strings.HasPrefix(lower, "accept-") || strings.HasPrefix(lower, "if-") {
			return ErrInvalid
		}
	} else if s.Header != "" {
		return ErrInvalid
	}
	return nil
}

func digest(value []byte) string { sum := sha256.Sum256(value); return hex.EncodeToString(sum[:]) }
