package ai

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"
)

type anthropicBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
	Thinking  *string         `json:"thinking,omitempty"`
	Signature string          `json:"signature,omitempty"`
	Data      string          `json:"data,omitempty"`
}
type anthropicMessage struct {
	Role    string            `json:"role"`
	Content []json.RawMessage `json:"content"`
}
type anthropicUsage struct {
	Input       int `json:"input_tokens"`
	Output      int `json:"output_tokens"`
	CachedRead  int `json:"cache_read_input_tokens"`
	CachedWrite int `json:"cache_creation_input_tokens"`
}

func (u anthropicUsage) valid() bool {
	for _, n := range []int{u.Input, u.Output, u.CachedRead, u.CachedWrite} {
		if n < 0 || n > 100000000 {
			return false
		}
	}
	return true
}
func jsonObject(raw []byte) bool {
	var value map[string]json.RawMessage
	return json.Unmarshal(raw, &value) == nil && value != nil
}

// Convert neutral text/client tools, or round-trip a private continuation
// validated against this exact task, profile, credential and visible message.
func anthropicRequest(ctx context.Context, p Profile, key string, messages []ChatMessage, tools []ToolDefinition, limit int, stream bool) ([]byte, error) {
	// This protocol requires max_tokens. With no owner-specified output cap,
	// reserve a share of the configured model window rather than a fixed quota.
	if limit == 0 {
		limit = max(1, p.ContextLimit/4)
	}
	system := []string{}
	converted := []anthropicMessage{}
	pending := map[string]bool{}
	seen := map[string]bool{}
	appendMessage := func(role string, blocks []json.RawMessage) {
		if len(converted) > 0 && converted[len(converted)-1].Role == role {
			converted[len(converted)-1].Content = append(converted[len(converted)-1].Content, blocks...)
		} else {
			converted = append(converted, anthropicMessage{Role: role, Content: blocks})
		}
	}
	for _, m := range messages {
		if m.continuation != nil && (m.Role != "assistant" || !m.continuation.permits(ctx, p, key, m)) {
			return nil, ErrProfile
		}
		if m.Role == "system" {
			if len(converted) > 0 || len(m.ToolCalls) > 0 || m.ToolCallID != "" {
				return nil, ErrProfile
			}
			if m.Content != "" {
				system = append(system, m.Content)
			}
			continue
		}
		if m.Role == "tool" {
			if !pending[m.ToolCallID] || len(m.ToolCalls) > 0 {
				return nil, ErrProfile
			}
			delete(pending, m.ToolCallID)
			raw, _ := json.Marshal(anthropicBlock{Type: "tool_result", ToolUseID: m.ToolCallID, Content: m.Content})
			appendMessage("user", []json.RawMessage{raw})
			continue
		}
		if len(pending) > 0 || m.ToolCallID != "" || (m.Role != "user" && m.Role != "assistant") || (m.Role == "user" && len(m.ToolCalls) > 0) {
			return nil, ErrProfile
		}
		blocks := []anthropicBlock{}
		if m.Content != "" {
			blocks = append(blocks, anthropicBlock{Type: "text", Text: m.Content})
		}
		if len(m.ToolCalls) > 16 {
			return nil, ErrProfile
		}
		for _, call := range m.ToolCalls {
			if call.ID == "" || seen[call.ID] || call.Type != "function" || call.Function.Name == "" || !jsonObject([]byte(call.Function.Arguments)) {
				return nil, ErrProfile
			}
			seen[call.ID] = true
			pending[call.ID] = true
			blocks = append(blocks, anthropicBlock{Type: "tool_use", ID: call.ID, Name: call.Function.Name, Input: json.RawMessage(call.Function.Arguments)})
		}
		if len(blocks) == 0 {
			return nil, ErrProfile
		}
		rawBlocks := []json.RawMessage{}
		if m.continuation != nil {
			rawBlocks = m.continuation.blocks
		} else {
			for _, block := range blocks {
				raw, _ := json.Marshal(block)
				rawBlocks = append(rawBlocks, raw)
			}
		}
		appendMessage(m.Role, rawBlocks)
	}
	if len(converted) == 0 || converted[0].Role != "user" || converted[len(converted)-1].Role != "user" || len(pending) > 0 {
		return nil, ErrProfile
	}
	body := map[string]interface{}{"model": p.Model, "messages": converted, "max_tokens": limit, "stream": stream, "thinking": map[string]string{"type": "disabled"}}
	if p.Reasoning != "" && p.Reasoning != "off" {
		body["thinking"] = map[string]string{"type": "adaptive", "display": "omitted"}
		if p.Reasoning != "default" {
			body["output_config"] = map[string]string{"effort": p.Reasoning}
		}
	}
	if len(system) > 0 {
		body["system"] = strings.Join(system, "\n\n")
	}
	if len(tools) > 0 {
		definitions := []map[string]interface{}{}
		for _, tool := range tools {
			if tool.Type != "function" || tool.Function.Name == "" || !jsonObject(tool.Function.Parameters) {
				return nil, ErrProfile
			}
			definitions = append(definitions, map[string]interface{}{"name": tool.Function.Name, "description": tool.Function.Description, "input_schema": tool.Function.Parameters})
		}
		body["tools"] = definitions
		body["tool_choice"] = map[string]interface{}{"type": "auto", "disable_parallel_tool_use": true}
	}
	raw, err := json.Marshal(body)
	if err != nil || len(raw) > p.ContextLimit*3 {
		return nil, ErrProfile
	}
	return raw, nil
}

func anthropicChat(ctx context.Context, policy OutboundPolicy, p Profile, key string, messages []ChatMessage, tools []ToolDefinition, limit int, emit func(string) error) (ChatResult, error) {
	body, err := anthropicRequest(ctx, p, key, messages, tools, limit, emit != nil)
	if err != nil {
		return ChatResult{}, err
	}
	response, cleanup, err := modelRequest(ctx, policy, p, key, "/messages", body)
	if err != nil {
		return ChatResult{}, err
	}
	defer cleanup()
	defer response.Body.Close()
	var result ChatResult
	if emit != nil && strings.Contains(response.Header.Get("Content-Type"), "text/event-stream") {
		result, err = readAnthropicStreamMode(response.Body, emit, p.Reasoning != "off")
	} else {
		var raw []byte
		raw, err = io.ReadAll(io.LimitReader(response.Body, 2*1024*1024+1))
		if err != nil || len(raw) > 2*1024*1024 {
			err = ErrProviderResponse
		} else {
			result, err = parseAnthropicMessageMode(raw, p.Reasoning != "off")
		}
		if err == nil && emit != nil && result.Message.Content != "" {
			err = emit(result.Message.Content)
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return ChatResult{}, ctx.Err()
		}
		return ChatResult{}, err
	}
	bindContinuation(ctx, p, key, &result.Message)
	accountChatUsage(&result, len(body))
	return result, nil
}

func parseAnthropicMessage(raw []byte) (ChatResult, error) {
	return parseAnthropicMessageMode(raw, false)
}
func parseAnthropicMessageMode(raw []byte, thinking bool) (ChatResult, error) {
	var message struct {
		Type       string            `json:"type"`
		Role       string            `json:"role"`
		Content    []json.RawMessage `json:"content"`
		StopReason string            `json:"stop_reason"`
		Usage      anthropicUsage    `json:"usage"`
	}
	if len(raw) > 2*1024*1024 || !utf8.Valid(raw) || json.Unmarshal(raw, &message) != nil || message.Type != "message" || message.Role != "assistant" || !message.Usage.valid() {
		return ChatResult{}, ErrProviderResponse
	}
	result, err := parseAnthropicBlocks(message.Content, thinking)
	if err != nil || !validAnthropicStop(message.StopReason, len(result.Message.ToolCalls)) {
		return ChatResult{}, ErrProviderResponse
	}
	result.InputTokens = message.Usage.Input + message.Usage.CachedRead + message.Usage.CachedWrite
	result.OutputTokens = message.Usage.Output
	return result, nil
}

func parseAnthropicBlocks(content []json.RawMessage, thinking bool) (ChatResult, error) {
	if len(content) > 32 {
		return ChatResult{}, ErrProviderResponse
	}
	result := ChatResult{Message: ChatMessage{Role: "assistant"}}
	seen := map[string]bool{}
	private := false
	size := 2
	for _, raw := range content {
		size += len(raw) + 1
		if size > 2*1024*1024 {
			return ChatResult{}, ErrProviderResponse
		}
		var block anthropicBlock
		if json.Unmarshal(raw, &block) != nil {
			return ChatResult{}, ErrProviderResponse
		}
		switch block.Type {
		case "text":
			result.Message.Content += block.Text
		case "tool_use":
			if block.ID == "" || seen[block.ID] || block.Name == "" || !jsonObject(block.Input) || len(result.Message.ToolCalls) >= 16 {
				return ChatResult{}, ErrProviderResponse
			}
			seen[block.ID] = true
			call := ToolCall{ID: block.ID, Type: "function"}
			call.Function.Name = block.Name
			call.Function.Arguments = string(block.Input)
			result.Message.ToolCalls = append(result.Message.ToolCalls, call)
		case "thinking":
			if !thinking || block.Thinking == nil || block.Signature == "" {
				return ChatResult{}, ErrProviderResponse
			}
			private = true
		case "redacted_thinking":
			if !thinking || block.Data == "" {
				return ChatResult{}, ErrProviderResponse
			}
			private = true
		default:
			return ChatResult{}, ErrProviderResponse
		}
	}
	if private {
		result.Message.continuation = &providerContinuation{blocks: content, bytes: size}
	}
	return result, nil
}
func validAnthropicStop(reason string, calls int) bool {
	return (reason == "end_turn" && calls == 0) || (reason == "tool_use" && calls > 0)
}
