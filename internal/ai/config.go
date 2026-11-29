package ai

import (
	"encoding/base64"
	"encoding/json"
	"strings"
)

// ParseKeyring consumes GEMSNOTE_AI_KEYS (a JSON object of version -> base64
// 32-byte key) and GEMSNOTE_AI_ACTIVE_KEY. It never includes input in errors.
func ParseKeyring(encoded, active string) (Keyring, error) {
	var values map[string]string
	if len(encoded) > 16384 || json.Unmarshal([]byte(encoded), &values) != nil || len(values) == 0 || len(values) > 16 {
		return Keyring{}, ErrCredentials
	}
	keys := make(map[string][]byte, len(values))
	for version, value := range values {
		if version == "" || len(version) > 64 || strings.ContainsAny(version, ".\x00\r\n") {
			return Keyring{}, ErrCredentials
		}
		key, err := base64.StdEncoding.DecodeString(value)
		if err != nil || len(key) != 32 {
			return Keyring{}, ErrCredentials
		}
		keys[version] = key
	}
	result := Keyring{Active: active, Keys: keys}
	if _, err := result.aead(active); err != nil {
		return Keyring{}, err
	}
	return result, nil
}
