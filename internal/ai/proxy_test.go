package ai

import (
	"strings"
	"testing"
	"time"
)

func TestProxyStateIsolation(t *testing.T) {
	store := Profiles{Keys: Keyring{Active: "v1", Keys: map[string][]byte{"v1": []byte(strings.Repeat("k", 32))}}}
	original := proxyState{Expires: time.Now().Add(time.Hour).Unix()}
	encrypted, err := store.sealProxyState("owner", "profile", original)
	if err != nil {
		t.Fatal(err)
	}
	var decoded proxyState
	if err = store.openProxyState("owner", "profile", encrypted, &decoded); err != nil || decoded.Expires != original.Expires {
		t.Fatal("proxy state failed to round-trip", err)
	}
	for _, test := range []struct{ owner, profile, token string }{{"other", "profile", encrypted}, {"owner", "other", encrypted}, {"owner", "profile", encrypted[:len(encrypted)-4] + "xxxx"}} {
		if store.openProxyState(test.owner, test.profile, test.token, &decoded) == nil {
			t.Fatal("proxy state accepted another account/profile or tampering")
		}
	}
}
