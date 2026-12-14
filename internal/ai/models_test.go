package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestModelReasoningValidation(t *testing.T) {
	for _, test := range []struct {
		style, model, level, expected string
		valid                         bool
	}{
		{"openai-chat", "custom-model", "", "default", true},
		{"openai-chat", "custom-model", "off", "default", true},
		{"openai-chat", "custom-model", "default", "default", true},
		{"openai-chat", "custom-model", "none", "none", false},
		{"openai-chat", "custom-model", "low", "low", false},
		{"openai-chat", "gpt-5.4", "none", "none", true},
		{"openai-chat", "gpt-5.4", "high", "high", true},
		{"openai-chat", "gpt-5.4-2026-03-05", "xhigh", "xhigh", true},
		{"openai-chat", "gpt-5.4-custom", "high", "high", true},
		{"openai-chat", "gpt-5-mini", "minimal", "minimal", true},
		{"openai-chat", "gpt-5-mini", "none", "none", false},
		{"openai-chat", "openai/gpt-5.5-2026-04-23", "xhigh", "xhigh", true},
		{"openai-chat", "gpt-6.2-sol", "none", "none", false},
		{"openai-chat", "gpt-4.1", "high", "high", false},
		{"openai-chat", "gemini-4-hydrogen", "xhigh", "xhigh", true},
		{"openai-chat", "gemini-4-hydrogen", "none", "none", false},
		{"openai-chat", "gpt-5.4", "max", "max", false},
		{"openai-chat", "gpt-6-luna", "", "default", true},
		{"openai-chat", "gpt-6-luna", "none", "none", true},
		{"openai-chat", "gpt-6-luna", "max", "max", true},
		{"openai-chat", "gpt-6-luna-preview", "none", "none", false},
		{"anthropic-messages", "custom-model", "", "off", true},
		{"anthropic-messages", "custom-model", "off", "off", true},
		{"anthropic-messages", "claude-sonnet-5", "high", "high", true},
		{"anthropic-messages", "claude-sonnet-5", "default", "default", true},
		{"anthropic-messages", "claude-opus-5-5", "", "default", true},
		{"anthropic-messages", "claude-opus-5-5", "off", "off", false},
		{"anthropic-messages", "claude-opus-5-5", "max", "max", true},
		{"unknown", "gpt-5.4", "high", "high", false},
	} {
		p := Profile{APIStyle: test.style, Model: test.model, Reasoning: test.level}
		err := normalizeReasoning(&p)
		if (err == nil) != test.valid || p.Reasoning != test.expected {
			t.Fatalf("%+v: %+v %v", test, p, err)
		}
	}
	// Capability collections are fresh values, not mutable global policy.
	protocols := Protocols()
	protocols[0].Models[0].ReasoningLevels[0] = "injected"
	if err := normalizeReasoning(&Profile{APIStyle: "openai-chat", Model: "gpt-5.4", Reasoning: "default"}); err != nil {
		t.Fatal("capability mutation changed validation")
	}
}

func TestOpenAIReasoningEffortReachesProvider(t *testing.T) {
	for _, level := range []string{"default", "none", "low", "medium", "high", "xhigh"} {
		t.Run(level, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var body map[string]interface{}
				if json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Error("invalid JSON")
					w.WriteHeader(400)
					return
				}
				actual, exists := body["reasoning_effort"]
				if level == "default" {
					if exists {
						t.Error("model default was overridden")
					}
				} else if actual != level {
					t.Error("effort omitted or changed", actual)
				}
				if body["model"] != "gpt-5.4" || body["thinking"] != nil || body["output_config"] != nil {
					t.Error("wrong model/native parameters")
				}
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"Visible answer","reasoning_content":"PRIVATE"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":40,"completion_tokens_details":{"reasoning_tokens":30}}}`)
			}))
			defer server.Close()
			p := Profile{APIStyle: "openai-chat", Model: "gpt-5.4", Reasoning: level, BaseURL: server.URL, ContextLimit: 32768}
			result, err := chat(context.Background(), OutboundPolicy{PrivateOrigins: []string{server.URL}}, p, "fixture", []ChatMessage{{Role: "user", Content: "test"}}, nil, 64)
			if err != nil || calls != 1 || result.Message.Content != "Visible answer" || result.OutputTokens != 40 {
				t.Fatalf("%+v %v calls=%d", result, err, calls)
			}
			p.Model = "unverified-alias"
			if level != "default" {
				if _, err := chat(context.Background(), OutboundPolicy{PrivateOrigins: []string{server.URL}}, p, "fixture", []ChatMessage{{Role: "user", Content: "test"}}, nil, 64); err != ErrProfile || calls != 1 {
					t.Fatal("invalid effort sent a paid request", err, calls)
				}
			}
		})
	}
}

func TestLunaSendsExplicitNoneWithFunctionTools(t *testing.T) {
	p := Profile{APIStyle: "openai-chat", Model: "gpt-6-luna", Reasoning: "none"}
	if err := normalizeReasoning(&p); err != nil {
		t.Fatal(err)
	}
	tools := []ToolDefinition{{Type: "function"}}
	body := openAIChatBody(p, nil, tools, 16, true)
	if body["reasoning_effort"] != "none" || len(body["tools"].([]ToolDefinition)) != 1 {
		t.Fatal("Luna request omitted the explicit effort or the function tool")
	}
}

func TestQwenReasoningUsesProviderToggle(t *testing.T) {
	profile := Profile{APIStyle: "openai-chat", Model: "qwen3.5-plus", BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1"}
	for _, level := range []string{"default", "none", "on"} {
		profile.Reasoning = level
		if err := normalizeReasoning(&profile); err != nil {
			t.Fatal(err)
		}
		body := openAIChatBody(profile, nil, nil, 128, true)
		want, explicit := level == "on", level != "default"
		toggle, exists := body["enable_thinking"]
		if exists != explicit || (exists && toggle != want) || body["reasoning_effort"] != nil {
			t.Fatalf("level %s encoded as %#v", level, body)
		}
	}
	profile.BaseURL = "https://other.example/v1"
	if err := normalizeReasoning(&profile); err != ErrProfile {
		t.Fatalf("Qwen-specific toggle accepted for another provider: %v", err)
	}
}
