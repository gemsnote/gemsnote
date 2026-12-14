package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestOpenAIResponsesRouting(t *testing.T) {
	const official = "https://api.openai.com/v1"
	for _, test := range []struct {
		model, base string
		want        bool
	}{
		{"gpt-5", official, true},
		{"gpt-5-mini", official, true},
		{"gpt-5.4-mini-2026-03-17", official, true},
		{"gpt-5.6-sol", official, true},
		{"gpt-6.3-astra", official, true},
		{"gpt-7", official, true},
		{"gpt-4.1", official, false},
		{"gpt-oss-120b", official, false},
		{"o4-mini", official, false},
		{"gpt-5.4", "https://gateway.example/v1", false},
		{"gpt-6.3-astra", "https://api.openai.com.example/v1", false},
		{"gpt-6.3-astra", "http://api.openai.com/v1", false},
		{"gpt-6.3-astra", "https://api.openai.com:8443/v1", false},
	} {
		p := Profile{APIStyle: "openai-chat", BaseURL: test.base, Model: test.model}
		if got := usesOpenAIResponses(p); got != test.want {
			t.Errorf("%s at %s: Responses=%t, want %t", test.model, test.base, got, test.want)
		}
	}
}

func TestAstraResponsesToolContinuation(t *testing.T) {
	profile := Profile{APIStyle: "openai-chat", BaseURL: "https://api.openai.com/v1", Model: "gpt-6.3-astra", Reasoning: "low", ContextLimit: 32768}
	ctx := withProviderRun(context.Background(), "user", "conversation")
	completed := `{"status":"completed","output":[{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"opaque"},{"type":"function_call","call_id":"call_1","name":"ping","arguments":"{}","status":"completed"}],"usage":{"input_tokens":80,"output_tokens":30}}`
	result, err := readResponsesStream(strings.NewReader("data: {\"type\":\"response.completed\",\"response\":"+completed+"}\n\n"), func(string) error { return nil })
	if err != nil || len(result.Message.ToolCalls) != 1 || result.OutputTokens != 30 {
		t.Fatalf("invalid streamed tool result: %v", err)
	}
	bindContinuation(ctx, profile, "key", &result.Message)
	neutral, err := json.Marshal(result.Message)
	if err != nil || strings.Contains(string(neutral), "opaque") {
		t.Fatal("private continuation leaked into neutral JSON")
	}
	history := []ChatMessage{
		{Role: "user", Content: "Ping"}, result.Message,
		{Role: "tool", ToolCallID: "call_1", Content: "Pong"},
	}
	wire, err := responsesBody(ctx, profile, "key", history, nil, 1024, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"store":false`, `"effort":"low"`, `"encrypted_content":"opaque"`, `"type":"function_call_output"`, `"output":"Pong"`} {
		if !strings.Contains(string(wire), expected) {
			t.Fatalf("missing %s from Responses request", expected)
		}
	}
	history[1].Content = "modified"
	if _, err := responsesBody(ctx, profile, "key", history, nil, 1024, true); err != ErrContextChanged {
		t.Fatalf("changed visible continuation accepted: %v", err)
	}
	if !usesOpenAIResponses(profile) {
		t.Fatal("official Astra profile did not select Responses")
	}
	profile.BaseURL = "https://gateway.example/v1"
	if usesOpenAIResponses(profile) {
		t.Fatal("custom compatibility endpoint was switched to Responses")
	}
}

func TestAstraIncompleteStreamDoesNotReturnTool(t *testing.T) {
	stream := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Searching\"}\n\n" +
		"data: {\"type\":\"response.incomplete\"}\n\n"
	var visible strings.Builder
	result, err := readResponsesStream(strings.NewReader(stream), func(delta string) error {
		visible.WriteString(delta)
		return nil
	})
	if !errors.Is(err, ErrProviderResponse) || visible.String() != "Searching" || len(result.Message.ToolCalls) != 0 {
		t.Fatalf("unexpected incomplete stream result: %v", err)
	}
}
