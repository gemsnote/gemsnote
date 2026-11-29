package ai

import (
	"bytes"
	"strings"
	"testing"
)

func TestCredentialEncryptionAndIsolation(t *testing.T) {
	k := Keyring{Active: "k1", Keys: map[string][]byte{"k1": bytes.Repeat([]byte{1}, 32)}}
	first, err := k.Encrypt("user", "profile", "secret-api-key")
	if err != nil {
		t.Fatal(err)
	}
	second, _ := k.Encrypt("user", "profile", "secret-api-key")
	if first == second || strings.Contains(first, "secret-api-key") {
		t.Fatal("unsafe ciphertext")
	}
	if plain, err := k.Decrypt("user", "profile", first); err != nil || plain != "secret-api-key" {
		t.Fatal("round trip failed", err)
	}
	for _, scope := range [][2]string{{"other", "profile"}, {"user", "other"}} {
		if _, err := k.Decrypt(scope[0], scope[1], first); err == nil {
			t.Fatal("credential scope bypass")
		}
	}
	if _, err := k.Decrypt("user", "profile", first[:len(first)-5]+"AAAAA"); err == nil {
		t.Fatal("tampering accepted")
	}
	k.Keys["k2"] = bytes.Repeat([]byte{2}, 32)
	k.Active = "k2"
	if _, err := k.Decrypt("user", "profile", first); err != nil {
		t.Fatal("old key unavailable during rotation")
	}
	delete(k.Keys, "k1")
	if _, err := k.Decrypt("user", "profile", first); err == nil {
		t.Fatal("retired key accepted")
	}
}
