package mcp

import (
	"context"
	"encoding/json"
	"time"
)

type previewProof struct {
	Digest  string
	Expires int64
	Tools   []Tool
}

func (s Store) previewSecret(ctx context.Context, in ServiceInput) (string, error) {
	if in.Mode == "personal" || in.Auth == "none" {
		return "", nil
	}
	if in.Credential != nil {
		return *in.Credential, nil
	}
	if in.ClearCredential || in.ID == "" {
		return "", ErrCredentials
	}
	old, err := s.get(ctx, in.ID)
	if err != nil {
		return "", err
	}
	if old.Version != in.Version {
		return "", ErrConflict
	}
	if old.Mode != in.Mode || old.Endpoint != in.Endpoint || old.Auth != in.Auth || old.Header != in.Header {
		return "", ErrCredentials
	}
	raw, err := unseal(s.Keys, binding(old, "", old.CredentialVersion), old.secret, MaxCredentialBytes)
	return string(raw), err
}
func previewDigest(in ServiceInput, secret string) string {
	raw, _ := json.Marshal([]interface{}{in.ID, in.Version, in.Mode, in.Endpoint, in.Auth, in.Header, in.TimeoutSeconds, secret})
	return digest(raw)
}
func (s Store) Preview(ctx context.Context, in ServiceInput, personalCredential string) ([]Tool, string, error) {
	if err := validateService(in); err != nil {
		return nil, "", err
	}
	if err := validateEndpoint(in.Endpoint); err != nil {
		return nil, "", err
	}
	secret, err := s.previewSecret(ctx, in)
	if err != nil {
		return nil, "", err
	}
	actualSecret := secret
	if in.Mode == "personal" {
		if !validSecret(personalCredential) {
			return nil, "", ErrCredentials
		}
		actualSecret = personalCredential
	}
	ctx, cancel := context.WithTimeout(ctx, in.Service.Timeout())
	defer cancel()
	tools, err := s.remote().Discover(ctx, in.Service, actualSecret)
	if err != nil {
		if validID(in.ID) && in.Mode == "public" && in.Credential == nil && !in.ClearCredential {
			if old, e := s.get(ctx, in.ID); e == nil && old.Version == in.Version && old.Mode == in.Mode && old.Endpoint == in.Endpoint && old.Auth == in.Auth && old.Header == in.Header {
				s.recordCheck(ctx, old, "unavailable")
			}
		}
		return nil, "", err
	}
	proof, err := s.sealPreview(in, secret, tools)
	return tools, proof, err
}

func (s Store) sealPreview(in ServiceInput, secret string, tools []Tool) (string, error) {
	raw, err := json.Marshal(previewProof{Digest: previewDigest(in, secret), Expires: time.Now().Add(10 * time.Minute).Unix(), Tools: tools})
	if err != nil {
		return "", err
	}
	return seal(s.Keys, scope("preview", in.TestOwner, in.ID, "v1"), raw, MaxResponseBytes/2)
}
func (s Store) checkedPreview(ctx context.Context, in ServiceInput) ([]Tool, error) {
	raw, err := unseal(s.Keys, scope("preview", in.TestOwner, in.ID, "v1"), in.TestToken, MaxResponseBytes/2)
	if err != nil {
		return nil, ErrTestRequired
	}
	secret, err := s.previewSecret(ctx, in)
	if err != nil {
		return nil, err
	}
	var proof previewProof
	if json.Unmarshal(raw, &proof) != nil || proof.Expires < time.Now().Unix() || proof.Digest != previewDigest(in, secret) {
		return nil, ErrTestRequired
	}
	return proof.Tools, nil
}
