package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const anthropicFixture = `event: message_start
data: {"type":"message_start","message":{"type":"message","role":"assistant","content":[],"usage":{"input_tokens":12,"cache_read_input_tokens":3,"cache_creation_input_tokens":2,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"你好😀"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: ping
data: {"type":"ping"}

event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_fixture","name":"propose_note_updates","input":{}}}

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"title\":"}}

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"新标题\"}"}}

event: content_block_stop
data: {"type":"content_block_stop","index":1}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":9}}

event: message_stop
data: {"type":"message_stop"}

`

func TestAnthropicNativeProtocol(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprint(streaming), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "fixture-key" || r.Header.Get("anthropic-version") != "2026-10-21" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
					t.Error("incorrect native authentication or endpoint")
				}
				var request map[string]json.RawMessage
				if json.NewDecoder(r.Body).Decode(&request) != nil {
					t.Fatal("invalid request")
				}
				if string(request["max_tokens"]) != "64" || string(request["stream"]) != fmt.Sprint(streaming) || request["store"] != nil || request["max_completion_tokens"] != nil || string(request["thinking"]) != `{"type":"disabled"}` {
					t.Error("cross-provider parameters leaked")
				}
				if !strings.Contains(string(request["tools"]), `"input_schema"`) || !strings.Contains(string(request["tool_choice"]), `"disable_parallel_tool_use":true`) {
					t.Error("native tool definition missing")
				}
				if streaming {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, anthropicFixture)
				} else {
					fmt.Fprint(w, `{"type":"message","role":"assistant","content":[{"type":"text","text":"你好😀"},{"type":"tool_use","id":"toolu_fixture","name":"propose_note_updates","input":{"title":"新标题"}}],"stop_reason":"tool_use","usage":{"input_tokens":12,"cache_read_input_tokens":3,"cache_creation_input_tokens":2,"output_tokens":9}}`)
				}
			}))
			defer server.Close()
			p := Profile{APIStyle: "anthropic-messages", Model: "fixture", BaseURL: server.URL + "/v1", ContextLimit: 32768}
			var emitted strings.Builder
			var emit func(string) error
			if streaming {
				emit = func(s string) error { emitted.WriteString(s); return nil }
			}
			result, err := chatWithEvents(context.Background(), OutboundPolicy{PrivateOrigins: []string{server.URL}}, p, "fixture-key", []ChatMessage{{Role: "system", Content: "authorized tools only"}, {Role: "user", Content: "Improve"}}, currentNoteTools(true), 64, emit)
			if err != nil || result.Message.Content != "你好😀" || result.InputTokens != 17 || result.OutputTokens != 9 || len(result.Message.ToolCalls) != 1 || result.Message.ToolCalls[0].Function.Arguments != `{"title":"新标题"}` {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if streaming && emitted.String() != "你好😀" {
				t.Fatal("text deltas were lost")
			}
		})
	}
}

func TestAnthropicNeutralHistory(t *testing.T) {
	call := ToolCall{ID: "read1", Type: "function"}
	call.Function.Name = "get_current_note"
	call.Function.Arguments = `{}`
	messages := []ChatMessage{{Role: "system", Content: "system"}, {Role: "user", Content: "context"}, {Role: "user", Content: "message"}, {Role: "assistant", Content: "Reading", ToolCalls: []ToolCall{call}}, {Role: "tool", ToolCallID: "read1", Content: `{"title":"Data"}`}}
	raw, err := anthropicRequest(context.Background(), Profile{Model: "fixture", ContextLimit: 32768}, "fixture", messages, currentNoteTools(true), 64, true)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		System   string `json:"system"`
		Messages []struct {
			Role    string           `json:"role"`
			Content []anthropicBlock `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(raw, &result) != nil || result.System != "system" || len(result.Messages) != 3 || len(result.Messages[0].Content) != 2 || result.Messages[1].Content[1].Type != "tool_use" || result.Messages[2].Content[0].ToolUseID != "read1" {
		t.Fatalf("incorrect conversion: %s", raw)
	}
	for _, bad := range [][]ChatMessage{
		{{Role: "tool", ToolCallID: "orphan", Content: "untrusted"}},
		{{Role: "user", Content: "hi"}, {Role: "system", Content: "late"}},
		messages[:len(messages)-1],
		append(append([]ChatMessage{}, messages...), messages[len(messages)-1]),
	} {
		if _, err := anthropicRequest(context.Background(), Profile{ContextLimit: 32768}, "fixture", bad, nil, 64, false); err != ErrProfile {
			t.Fatalf("invalid history accepted: %v", err)
		}
	}
}

func TestAnthropicStreamRejectsIncompleteAndForeignBlocks(t *testing.T) {
	bad := []string{
		strings.Replace(anthropicFixture, "event: message_stop\ndata: {\"type\":\"message_stop\"}", "", 1),
		strings.Replace(anthropicFixture, `"stop_reason":"tool_use"`, `"stop_reason":"max_tokens"`, 1),
		strings.Replace(anthropicFixture, `"type":"text","text":""`, `"type":"thinking","thinking":"DO NOT EXPOSE"`, 1),
		strings.Replace(anthropicFixture, `"index":1,"delta"`, `"index":4,"delta"`, 1),
		strings.Replace(anthropicFixture, `"partial_json":"\"新标题\"}"`, `"partial_json":"broken"`, 1),
		strings.Replace(anthropicFixture, "event: message_delta", "event: content_block_delta", 1),
		strings.Replace(anthropicFixture, `{"type":"ping"}`, `{"type":"error","error":{"message":"secret fixture-key"}}`, 1),
	}
	for i, fixture := range bad {
		result, err := readAnthropicStream(strings.NewReader(fixture), func(s string) error {
			if strings.Contains(s, "DO NOT EXPOSE") {
				t.Fatal("thinking leaked")
			}
			return nil
		})
		if err == nil || len(result.Message.ToolCalls) > 0 {
			t.Fatalf("invalid stream %d accepted: %+v %v", i, result, err)
		}
		if strings.Contains(err.Error(), "fixture-key") {
			t.Fatal("provider error leaked")
		}
	}
	stopped := errors.New("event storage failed")
	if _, err := readAnthropicStream(strings.NewReader(anthropicFixture), func(string) error { return stopped }); err != stopped {
		t.Fatal("delivery error ignored", err)
	}
}

func TestAnthropicResponseAndErrors(t *testing.T) {
	for _, raw := range []string{
		`{"type":"message","role":"assistant","content":[],"stop_reason":"max_tokens"}`,
		`{"type":"message","role":"assistant","content":[{"type":"tool_use","id":"x","name":"read","input":null}],"stop_reason":"tool_use"}`,
		`{"type":"message","role":"assistant","content":[{"type":"thinking","thinking":"hidden"}],"stop_reason":"end_turn"}`,
		`{"type":"message","role":"assistant","content":[],"stop_reason":"tool_use"}`,
		`{"type":"message","role":"assistant","content":[],"stop_reason":"end_turn","usage":{"input_tokens":-1}}`,
	} {
		if _, err := parseAnthropicMessage([]byte(raw)); err != ErrProviderResponse {
			t.Fatal("invalid message accepted", raw, err)
		}
	}
	for _, status := range []int{401, 403, 429, 500} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			fmt.Fprint(w, "secret provider details")
		}))
		p := Profile{APIStyle: "anthropic-messages", BaseURL: server.URL, Model: "fixture", ContextLimit: 32768}
		_, err := chat(context.Background(), OutboundPolicy{PrivateOrigins: []string{server.URL}}, p, "fixture-key", []ChatMessage{{Role: "user", Content: "test"}}, nil, 64)
		server.Close()
		expected := ErrProvider
		if status == 401 || status == 403 {
			expected = ErrProviderCredentials
		}
		if status == 429 {
			expected = ErrProviderLimit
		}
		if err != expected {
			t.Fatalf("status %d: %v", status, err)
		}
	}
}
