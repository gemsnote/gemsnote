package ai

import "testing"

func TestProfileLimitsAreOwnerControlledAndUnlimitedByDefault(t *testing.T) {
	if !(ProfileLimits{}).Valid(32768) {
		t.Fatal("zero must mean unlimited/default")
	}
	for _, limits := range []ProfileLimits{{DailyRequests: -1}, {ConcurrentRequests: -1}, {MaxRounds: -1}, {TimeoutSeconds: -1}, {MaxOutputTokens: -1}, {MaxOutputTokens: 32768}} {
		if limits.Valid(32768) {
			t.Fatalf("invalid limits accepted: %+v", limits)
		}
	}
	if !(ProfileLimits{DailyRequests: 1000000, ConcurrentRequests: 1000, MaxRounds: 10000, TimeoutSeconds: 3600, MaxOutputTokens: 32000}).Valid(32768) {
		t.Fatal("old deployment caps still applied")
	}
}
