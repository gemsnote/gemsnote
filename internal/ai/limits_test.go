package ai

import "testing"

func TestLimitsValidation(t *testing.T) {
	if l, err := ParseLimits(""); err != nil || l != DefaultLimits() {
		t.Fatal("invalid defaults", l, err)
	}
	l, err := ParseLimits(`{"dailyRuns":12,"activeRuns":1,"maxResponseTokens":100}`)
	if err != nil || l.DailyRuns != 12 || l.ActiveRuns != 1 || l.MaxResponseTokens != 100 || l.MaxSessions != 500 {
		t.Fatal("override failed", l, err)
	}
	for _, raw := range []string{`null`, `[]`, `{"unknown":1}`, `{"dailyRuns":0}`, `{"activeRuns":17}`, `{"taskTimeoutSeconds":300}`, `{"maxResponseTokens":65536}`, `{"maxOutputTokens":100}`, `{"dailyRuns":null}`, `{"maxRounds":1.5}`, `{} {}`, `{"maxReadNotes":51}`} {
		if _, err := ParseLimits(raw); err != ErrLimits {
			t.Errorf("accepted invalid limits %s: %v", raw, err)
		}
	}
}
