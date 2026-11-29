package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestChatNativeToolsAndCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("wrong model request")
		}
		if r.Header.Get("Cookie") != "" {
			t.Error("browser credentials leaked")
		}
		var body map[string]interface{}
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid request JSON")
		}
		if body["stream"] != false || body["store"] != false || body["model"] != "fixture-model" {
			t.Error("wrong request parameters")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call1","type":"function","function":{"name":"get_current_note","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`))
	}))
	defer server.Close()
	p := Profile{Model: "fixture-model", APIStyle: "openai-chat", BaseURL: server.URL + "/v1", ContextLimit: 32768}
	result, err := chat(context.Background(), OutboundPolicy{PrivateOrigins: []string{server.URL}}, p, "fixture-key", []ChatMessage{{Role: "user", Content: "read note"}}, nil, 64)
	if err != nil || len(result.Message.ToolCalls) != 1 || result.InputTokens != 10 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestChatRedactsProviderErrorsAndRejectsTruncation(t *testing.T) {
	for _, test := range []struct {
		status   int
		body     string
		expected error
	}{
		{401, `secret key is fixture-key`, ErrProviderCredentials},
		{429, `sensitive provider body`, ErrProviderLimit},
		{500, `sensitive provider body`, ErrProvider},
		{200, `{"choices":[{"message":{"role":"assistant","content":"partial"},"finish_reason":"length"}]}`, ErrProviderResponse},
		{200, `not JSON`, ErrProviderResponse},
	} {
		t.Run(test.expected.Error()+string(rune(test.status)), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(test.status); w.Write([]byte(test.body)) }))
			defer server.Close()
			_, err := chat(context.Background(), OutboundPolicy{PrivateOrigins: []string{server.URL}}, Profile{Model: "fixture", APIStyle: "openai-chat", BaseURL: server.URL, ContextLimit: 32768}, "fixture-key", []ChatMessage{{Role: "user", Content: "test"}}, nil, 16)
			if err != test.expected {
				t.Fatalf("unexpected error %v", err)
			}
		})
	}
}
