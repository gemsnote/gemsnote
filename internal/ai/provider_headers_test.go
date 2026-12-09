package ai

import (
	"context"
	"net/http"
	"testing"
)

func TestSubscriptionProviderHeaders(t *testing.T) {
	ctx := withProviderRun(withProviderSession(context.Background(), "conversation-1"), "owner", "run-2")
	for _, test := range []struct{ base, session, format string }{
		{"https://opencode.ai/inference/go/v1", "conversation-1", ""},
		{"https://api.cline.bot/api/v1", "", "openai"},
		{"https://api.openai.com/v1", "", ""},
	} {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, test.base+"/chat/completions", nil)
		setProviderHeaders(req, Profile{APIStyle: "openai-chat", BaseURL: test.base})
		if got := req.Header.Get("x-opencode-session"); got != test.session {
			t.Errorf("%s session %q", test.base, got)
		}
		if got := req.Header.Get("X-Response-Format"); got != test.format {
			t.Errorf("%s format %q", test.base, got)
		}
	}
}
