package ai

import (
	"errors"
	"strings"
	"testing"
)

func TestChatStreamDiagnosticWithoutExposingProviderData(t *testing.T) {
	for _, tc := range []struct{ stream, want string }{
		{"data: {broken fixture}\n\n", "invalid_chunk_json"},
		{"data: {\"choices\":[{\"delta\":{\"content\":17}}]}\n\n", "invalid_chunk_fields"},
		{"data: {\"choices\":[{},{}]}\n\n", "multiple_chunk_choices"},
		{"data: {\"error\":{\"message\":\"sensitive upstream details\"}}\n\n", "provider_error_event"},
		{"data: {\"choices\":[{\"index\":0,\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n", "output_truncated"},
		{"data: {\"choices\":[{\"index\":0,\"finish_reason\":\"stop\"}]}\n\n", "missing_stream_end"},
	} {
		_, err := readChatStream(strings.NewReader(tc.stream), func(string) error { return nil })
		var diagnostic providerResponseDiagnostic
		if !errors.Is(err, ErrProviderResponse) || !errors.As(err, &diagnostic) ||
			string(diagnostic) != tc.want || err.Error() != ErrProviderResponse.Error() {
			t.Fatalf("want diagnostic %s, got %v", tc.want, err)
		}
	}
}
