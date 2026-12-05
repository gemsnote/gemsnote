package mcp

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"io"
	"strings"

	"github.com/gemsnote/gemsnote/internal/ai"
)

// Scope is purpose-specific (public credential, personal credential or result)
// and binds ciphertext to its account/service/revision. JSON results have a
// separate bound and are not forced through the AI provider-secret API.
func scope(kind, owner, service, revision string) string {
	return "gemsnote:mcp:" + kind + "\x00" + owner + "\x00" + service + "\x00" + revision
}

func aead(keys ai.Keyring, version string) (cipher.AEAD, error) {
	if version == "" || strings.ContainsAny(version, ".\x00\r\n") || len(keys.Keys[version]) != 32 {
		return nil, ErrCredentials
	}
	block, err := aes.NewCipher(keys.Keys[version])
	if err != nil {
		return nil, ErrCredentials
	}
	return cipher.NewGCM(block)
}

func seal(keys ai.Keyring, binding string, plain []byte, limit int) (string, error) {
	if binding == "" || len(plain) == 0 || len(plain) > limit {
		return "", ErrCredentials
	}
	c, err := aead(keys, keys.Active)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, c.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return "", ErrCredentials
	}
	return keys.Active + "." + base64.RawURLEncoding.EncodeToString(c.Seal(nonce, nonce, plain, []byte(binding))), nil
}

func unseal(keys ai.Keyring, binding, encrypted string, limit int) ([]byte, error) {
	parts := strings.SplitN(encrypted, ".", 2)
	if len(parts) != 2 || len(encrypted) > 2*limit+256 {
		return nil, ErrCredentials
	}
	c, err := aead(keys, parts[0])
	if err != nil {
		return nil, err
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(raw) < c.NonceSize()+c.Overhead() {
		return nil, ErrCredentials
	}
	plain, err := c.Open(nil, raw[:c.NonceSize()], raw[c.NonceSize():], []byte(binding))
	if err != nil || len(plain) > limit {
		return nil, ErrCredentials
	}
	return plain, nil
}
