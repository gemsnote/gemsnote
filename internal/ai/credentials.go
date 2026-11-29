// Package ai contains the server-side agent's shared contracts and safeguards.
package ai

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"strings"
)

var ErrCredentials = errors.New("aiCredentialsUnavailable")

// Keyring supports reading old ciphertext while new writes use Active. Keys
// must be independent random 32-byte secrets, supplied outside the database.
type Keyring struct {
	Active string
	Keys   map[string][]byte
}

func (k Keyring) aead(version string) (cipher.AEAD, error) {
	key := k.Keys[version]
	if version == "" || len(key) != 32 {
		return nil, ErrCredentials
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrCredentials
	}
	return cipher.NewGCM(block)
}

func credentialScope(owner, profile string) ([]byte, error) {
	if owner == "" || profile == "" || strings.ContainsAny(owner+profile, "\x00\r\n") {
		return nil, ErrCredentials
	}
	return []byte("gemsnote:ai:credential\x00" + owner + "\x00" + profile), nil
}

func (k Keyring) Encrypt(owner, profile, secret string) (string, error) {
	scope, err := credentialScope(owner, profile)
	if err != nil || secret == "" || len(secret) > 16384 || strings.ContainsAny(secret, "\x00\r\n") || strings.ContainsAny(k.Active, ".\x00\r\n") {
		return "", ErrCredentials
	}
	aead, err := k.aead(k.Active)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return "", ErrCredentials
	}
	sealed := aead.Seal(nonce, nonce, []byte(secret), scope)
	return k.Active + "." + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (k Keyring) Decrypt(owner, profile, encrypted string) (string, error) {
	scope, err := credentialScope(owner, profile)
	if err != nil {
		return "", err
	}
	parts := strings.SplitN(encrypted, ".", 2)
	if len(parts) != 2 || len(encrypted) > 32768 {
		return "", ErrCredentials
	}
	aead, err := k.aead(parts[0])
	if err != nil {
		return "", err
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(raw) < aead.NonceSize()+aead.Overhead() {
		return "", ErrCredentials
	}
	plain, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], scope)
	if err != nil {
		return "", ErrCredentials
	}
	return string(plain), nil
}
