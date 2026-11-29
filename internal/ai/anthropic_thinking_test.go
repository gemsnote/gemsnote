package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

const privateThought = "PRIVATE_THINKING_FIXTURE 😀\r\nunchanged"

func thinkingBlocks() []map[string]interface{} {
	return []map[string]interface{}{
		{"type": "thinking", "thinking": privateThought, "signature": "opaque-signature+/==", "native_extra": map[string]interface{}{"keep": true}},
		{"type": "redacted_thinking", "data": "opaque-encrypted-data", "native_extra": "keep"},
		{"type": "text", "text": "Reading the note."},
		{"type": "tool_use", "id": "native-read", "name": "get_current_note", "input": map[string]interface{}{}},
	}
}
func nativeThinkingStream(blocks []map[string]interface{}) string {
	var out strings.Builder
	event := func(data map[string]interface{}) {
		raw, _ := json.Marshal(data)
		fmt.Fprintf(&out, "event: %s\ndata: %s\n\n", data["type"], raw)
	}
	event(map[string]interface{}{"type": "message_start", "message": map[string]interface{}{"type": "message", "role": "assistant", "content": []interface{}{}, "usage": map[string]int{"input_tokens": 12, "output_tokens": 1}}})
	for index, block := range blocks {
		start := map[string]interface{}{}
		for key, value := range block {
			start[key] = value
		}
		switch block["type"] {
		case "thinking":
			start["thinking"] = ""
			start["signature"] = ""
		case "text":
			start["text"] = ""
		case "tool_use":
			start["input"] = map[string]interface{}{}
		}
		event(map[string]interface{}{"type": "content_block_start", "index": index, "content_block": start})
		delta := func(kind, key string, value interface{}) {
			event(map[string]interface{}{"type": "content_block_delta", "index": index, "delta": map[string]interface{}{"type": kind, key: value}})
		}
		switch block["type"] {
		case "thinking":
			points := []rune(block["thinking"].(string))
			half := len(points) / 2
			delta("thinking_delta", "thinking", string(points[:half]))
			delta("thinking_delta", "thinking", string(points[half:]))
			signature := block["signature"].(string)
			half = len(signature) / 2
			delta("signature_delta", "signature", signature[:half])
			delta("signature_delta", "signature", signature[half:])
		case "text":
			delta("text_delta", "text", block["text"])
		case "tool_use":
			raw, _ := json.Marshal(block["input"])
			delta("input_json_delta", "partial_json", string(raw))
		}
		event(map[string]interface{}{"type": "content_block_stop", "index": index})
	}
	event(map[string]interface{}{"type": "message_delta", "delta": map[string]string{"stop_reason": "tool_use"}, "usage": map[string]int{"output_tokens": 21}})
	event(map[string]interface{}{"type": "message_stop"})
	return out.String()
}

func TestAnthropicPrivateStateRoundTripAndIsolation(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprint(streaming), func(t *testing.T) {
			blocks := thinkingBlocks()
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				call := calls.Add(1)
				var body struct {
					Model    string            `json:"model"`
					Thinking map[string]string `json:"thinking"`
					Output   map[string]string `json:"output_config"`
					Messages []struct {
						Role    string                   `json:"role"`
						Content []map[string]interface{} `json:"content"`
					} `json:"messages"`
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Error("invalid JSON")
					w.WriteHeader(400)
					return
				}
				if body.Model != "claude-sonnet-5" || body.Thinking["type"] != "adaptive" || body.Thinking["display"] != "omitted" || body.Output["effort"] != "low" {
					t.Error("adaptive thinking was ignored or exposed")
				}
				if call == 2 {
					content := body.Messages[len(body.Messages)-2].Content
					// JSON numeric/map normalization is identical on both sides here.
					if !reflect.DeepEqual(content, blocks) {
						t.Error("native blocks changed across a tool result")
					}
					fmt.Fprint(w, `{"type":"message","role":"assistant","content":[{"type":"text","text":"Finished"}],"stop_reason":"end_turn","usage":{"input_tokens":20,"output_tokens":4}}`)
				} else if streaming {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, nativeThinkingStream(blocks))
				} else {
					json.NewEncoder(w).Encode(map[string]interface{}{"type": "message", "role": "assistant", "content": blocks, "stop_reason": "tool_use", "usage": map[string]int{"input_tokens": 12, "output_tokens": 21}})
				}
			}))
			defer server.Close()
			p := Profile{ID: "507f1f77bcf86cd799439011", Version: 1, APIStyle: "anthropic-messages", Model: "claude-sonnet-5", Reasoning: "low", BaseURL: server.URL, ContextLimit: 32768}
			ctx := withProviderRun(context.Background(), "owner", "run")
			policy := OutboundPolicy{PrivateOrigins: []string{server.URL}}
			messages := []ChatMessage{{Role: "user", Content: "Read my note"}}
			var emitted strings.Builder
			var emit func(string) error
			if streaming {
				emit = func(s string) error { emitted.WriteString(s); return nil }
			}
			first, err := chatWithEvents(ctx, policy, p, "fixture-key", messages, currentNoteTools(true), 128, emit)
			if err != nil || first.Message.continuation == nil || first.Message.Content != "Reading the note." || len(first.Message.ToolCalls) != 1 {
				t.Fatalf("native response failed: %v", err)
			}
			if streaming && emitted.String() != "Reading the note." {
				t.Fatal("private thinking entered the event callback")
			}
			raw, _ := json.Marshal(first)
			if strings.Contains(string(raw), "PRIVATE_THINKING") || strings.Contains(string(raw), "opaque-") {
				t.Fatal("private state entered neutral JSON")
			}
			var neutral ChatResult
			if json.Unmarshal(raw, &neutral) != nil || neutral.Message.continuation != nil {
				t.Fatal("private state survived JSON history")
			}
			size, err := encodedContextSize([]ChatMessage{first.Message}, nil)
			visible, _ := json.Marshal(map[string]interface{}{"messages": []ChatMessage{first.Message}, "tools": []ToolDefinition(nil)})
			if err != nil || size < len(visible)+first.Message.continuation.bytes {
				t.Fatal("opaque state bypassed admission budget")
			}
			fallback := first
			fallback.OutputTokens = 0
			accountChatUsage(&fallback, 1)
			if fallback.OutputTokens < first.Message.continuation.bytes {
				t.Fatal("missing usage ignored thinking output")
			}
			messages = append(messages, first.Message, ChatMessage{Role: "tool", ToolCallID: "native-read", Content: `{"title":"Note"}`})
			for _, mutate := range []func(context.Context, Profile, string, []ChatMessage) (context.Context, Profile, string, []ChatMessage){
				func(c context.Context, q Profile, k string, m []ChatMessage) (context.Context, Profile, string, []ChatMessage) {
					q.Version++
					return c, q, k, m
				},
				func(c context.Context, q Profile, k string, m []ChatMessage) (context.Context, Profile, string, []ChatMessage) {
					q.ID = "another-profile"
					return c, q, k, m
				},
				func(c context.Context, q Profile, k string, m []ChatMessage) (context.Context, Profile, string, []ChatMessage) {
					q.Model = "claude-opus-5-5"
					return c, q, k, m
				},
				func(c context.Context, q Profile, k string, m []ChatMessage) (context.Context, Profile, string, []ChatMessage) {
					q.BaseURL += "/other"
					return c, q, k, m
				},
				func(c context.Context, q Profile, k string, m []ChatMessage) (context.Context, Profile, string, []ChatMessage) {
					q.Reasoning = "high"
					return c, q, k, m
				},
				func(c context.Context, q Profile, k string, m []ChatMessage) (context.Context, Profile, string, []ChatMessage) {
					return withProviderRun(c, "other-owner", "run"), q, k, m
				},
				func(c context.Context, q Profile, k string, m []ChatMessage) (context.Context, Profile, string, []ChatMessage) {
					return withProviderRun(c, "owner", "other-run"), q, k, m
				},
				func(c context.Context, q Profile, k string, m []ChatMessage) (context.Context, Profile, string, []ChatMessage) {
					return c, q, "replacement-key", m
				},
				func(c context.Context, q Profile, k string, m []ChatMessage) (context.Context, Profile, string, []ChatMessage) {
					m = append([]ChatMessage{}, m...)
					m[1].Content = "changed"
					return c, q, k, m
				},
				func(c context.Context, q Profile, k string, m []ChatMessage) (context.Context, Profile, string, []ChatMessage) {
					m = append([]ChatMessage{}, m...)
					state := *m[1].continuation
					state.blocks = append([]json.RawMessage{}, state.blocks...)
					state.blocks[0] = json.RawMessage(`{"type":"thinking","thinking":"changed","signature":"different"}`)
					m[1].continuation = &state
					return c, q, k, m
				},
				func(c context.Context, q Profile, k string, m []ChatMessage) (context.Context, Profile, string, []ChatMessage) {
					q.APIStyle = "openai-chat"
					q.Model = "gpt-5.4"
					return c, q, k, m
				},
			} {
				other, profile, key, history := mutate(ctx, p, "fixture-key", messages)
				if _, err := chat(other, policy, profile, key, history, currentNoteTools(true), 128); err != ErrProfile || calls.Load() != 1 {
					t.Fatal("private state crossed task/profile/model/credential boundary", err, calls.Load())
				}
			}
			last, err := chat(ctx, policy, p, "fixture-key", messages, currentNoteTools(true), 128)
			if err != nil || last.Message.Content != "Finished" || calls.Load() != 2 {
				t.Fatal("signed continuation failed", err, calls.Load())
			}
		})
	}
}

func TestAnthropicThinkingRequiresCompleteSignedBlocks(t *testing.T) {
	for _, blocks := range [][]map[string]interface{}{
		{{"type": "thinking", "thinking": "hidden"}},
		{{"type": "thinking", "signature": "signed"}},
		{{"type": "redacted_thinking", "data": ""}},
	} {
		raw, _ := json.Marshal(map[string]interface{}{"type": "message", "role": "assistant", "content": blocks, "stop_reason": "end_turn"})
		if _, err := parseAnthropicMessageMode(raw, true); err != ErrProviderResponse {
			t.Fatal("incomplete private block accepted")
		}
	}
	stream := nativeThinkingStream(thinkingBlocks())
	for _, raw := range []string{strings.Replace(stream, `"type":"signature_delta"`, `"type":"thinking_delta"`, 1), strings.Replace(stream, `"type":"message_stop"`, `"type":"ping"`, 1)} {
		if _, err := readAnthropicStreamMode(strings.NewReader(raw), func(string) error { return nil }, true); err != ErrProviderResponse {
			t.Fatal("truncated/invalid signed stream accepted", err)
		}
	}
	if _, err := readAnthropicStream(strings.NewReader(stream), func(string) error { return nil }); err != ErrProviderResponse {
		t.Fatal("unsolicited thinking accepted in disabled mode")
	}
}
