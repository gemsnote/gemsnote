package ai

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Route GPT-5 and newer official OpenAI profiles through Responses while
// preserving the profile protocol and neutral message format used by clients.
func usesOpenAIResponses(p Profile) bool {
	if p.APIStyle != "openai-chat" {
		return false
	}
	base, err := url.Parse(p.BaseURL)
	if err != nil || base.Scheme != "https" || base.User != nil ||
		!strings.EqualFold(base.Hostname(), "api.openai.com") ||
		(base.Port() != "" && base.Port() != "443") {
		return false
	}
	model, ok := strings.CutPrefix(p.Model, "gpt-")
	if !ok {
		return false
	}
	if separator := strings.IndexAny(model, ".-"); separator != -1 {
		model = model[:separator]
	}
	major, err := strconv.Atoi(model)
	return err == nil && major >= 5
}

func responsesBody(ctx context.Context, p Profile, key string, messages []ChatMessage, tools []ToolDefinition, limit int, stream bool) ([]byte, error) {
	input := make([]any, 0, len(messages))
	for _, message := range messages {
		if message.continuation != nil {
			if message.Role != "assistant" || !message.continuation.permits(ctx, p, key, message) {
				return nil, ErrContextChanged
			}
			for _, block := range message.continuation.blocks {
				input = append(input, block)
			}
			continue
		}
		if message.Role == "tool" {
			input = append(input, map[string]string{"type": "function_call_output", "call_id": message.ToolCallID, "output": message.Content})
			continue
		}
		if message.Content != "" || message.Role != "assistant" || len(message.ToolCalls) == 0 {
			input = append(input, map[string]string{"role": message.Role, "content": message.Content})
		}
		for _, call := range message.ToolCalls {
			input = append(input, map[string]string{"type": "function_call", "call_id": call.ID, "name": call.Function.Name, "arguments": call.Function.Arguments})
		}
	}
	body := map[string]any{
		"model": p.Model, "input": input, "store": false, "stream": stream,
		"include": []string{"reasoning.encrypted_content"},
	}
	if p.Reasoning != "" && p.Reasoning != "default" {
		body["reasoning"] = map[string]string{"effort": p.Reasoning}
	}
	if limit > 0 {
		body["max_output_tokens"] = limit
	}
	if len(tools) > 0 {
		definitions := make([]map[string]any, 0, len(tools))
		for _, tool := range tools {
			definitions = append(definitions, map[string]any{
				"type": "function", "name": tool.Function.Name, "description": tool.Function.Description,
				"parameters": tool.Function.Parameters, "strict": false,
			})
		}
		body["tools"] = definitions
		body["parallel_tool_calls"] = false
	}
	raw, err := json.Marshal(body)
	if err != nil || len(raw) > p.ContextLimit*3 {
		return nil, ErrProfile
	}
	return raw, nil
}

func openAIResponsesChat(ctx context.Context, policy OutboundPolicy, p Profile, key string, messages []ChatMessage, tools []ToolDefinition, limit int, emit func(string) error) (ChatResult, error) {
	body, err := responsesBody(ctx, p, key, messages, tools, limit, emit != nil)
	if err != nil {
		return ChatResult{}, err
	}
	response, cleanup, err := modelRequest(ctx, policy, p, key, "/responses", body)
	if err != nil {
		return ChatResult{}, err
	}
	defer cleanup()
	defer response.Body.Close()

	var result ChatResult
	if emit != nil && strings.Contains(response.Header.Get("Content-Type"), "text/event-stream") {
		result, err = readResponsesStream(response.Body, emit)
	} else {
		var raw []byte
		raw, err = io.ReadAll(io.LimitReader(response.Body, 2*1024*1024+1))
		if err == nil {
			result, err = parseResponsesResult(raw)
		} else {
			err = ErrProviderResponse
		}
		if err == nil && emit != nil && result.Message.Content != "" {
			err = emit(result.Message.Content)
		}
	}
	if err != nil {
		logProviderResponseDiagnostic(ctx, p, "responses", err)
		if ctx.Err() != nil {
			return ChatResult{}, ctx.Err()
		}
		return ChatResult{}, err
	}
	bindContinuation(ctx, p, key, &result.Message)
	accountChatUsage(&result, len(body))
	return result, nil
}

func readResponsesStream(body io.Reader, emit func(string) error) (ChatResult, error) {
	scanner := bufio.NewScanner(io.LimitReader(body, 6*1024*1024))
	scanner.Buffer(make([]byte, 4096), 2*1024*1024)
	for scanner.Scan() {
		data, ok := strings.CutPrefix(scanner.Text(), "data:")
		if !ok {
			continue
		}
		var event struct {
			Type     string          `json:"type"`
			Delta    string          `json:"delta"`
			Response json.RawMessage `json:"response"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(data)), &event); err != nil {
			return ChatResult{}, ErrProviderResponse
		}
		switch event.Type {
		case "response.output_text.delta", "response.refusal.delta":
			if event.Delta != "" {
				if err := emit(event.Delta); err != nil {
					return ChatResult{}, err
				}
			}
		case "response.completed":
			return parseResponsesResult(event.Response)
		case "response.incomplete":
			var incomplete struct {
				Details struct{ Reason string } `json:"incomplete_details"`
			}
			if json.Unmarshal(event.Response, &incomplete) == nil && incomplete.Details.Reason == "max_output_tokens" {
				return ChatResult{}, providerOutputTruncated
			}
			return ChatResult{}, providerResponseDiagnostic("response_incomplete")
		case "response.failed", "error":
			return ChatResult{}, providerResponseDiagnostic("provider_error_event")
		}
	}
	return ChatResult{}, providerResponseDiagnostic("missing_stream_end")
}

func parseResponsesResult(raw []byte) (ChatResult, error) {
	var response struct {
		Status string            `json:"status"`
		Output []json.RawMessage `json:"output"`
		Usage  struct {
			Input  int `json:"input_tokens"`
			Output int `json:"output_tokens"`
		} `json:"usage"`
	}
	if len(raw) > 2*1024*1024 || !utf8.Valid(raw) || json.Unmarshal(raw, &response) != nil ||
		response.Status != "completed" || len(response.Output) == 0 || len(response.Output) > 64 ||
		response.Usage.Input < 0 || response.Usage.Output < 0 {
		return ChatResult{}, ErrProviderResponse
	}
	message := ChatMessage{Role: "assistant"}
	var content strings.Builder
	seen := make(map[string]bool)
	var blocks []json.RawMessage
	for _, block := range response.Output {
		var item struct {
			Type, Role, Status, Name, Arguments string
			CallID                              string `json:"call_id"`
			EncryptedContent                    string `json:"encrypted_content"`
			Content                             []struct {
				Type, Text, Refusal string
			}
		}
		if json.Unmarshal(block, &item) != nil {
			return ChatResult{}, ErrProviderResponse
		}
		switch item.Type {
		case "reasoning":
			if item.EncryptedContent == "" {
				continue
			}
		case "message":
			if item.Role != "assistant" || item.Status != "completed" {
				return ChatResult{}, ErrProviderResponse
			}
			for _, part := range item.Content {
				switch part.Type {
				case "output_text":
					content.WriteString(part.Text)
				case "refusal":
					content.WriteString(part.Refusal)
				default:
					return ChatResult{}, ErrProviderResponse
				}
			}
		case "function_call":
			if item.CallID == "" || seen[item.CallID] || item.Name == "" || (item.Status != "" && item.Status != "completed") ||
				len(message.ToolCalls) >= 16 || !json.Valid([]byte(item.Arguments)) {
				return ChatResult{}, ErrProviderResponse
			}
			seen[item.CallID] = true
			call := ToolCall{ID: item.CallID, Type: "function"}
			call.Function.Name, call.Function.Arguments = item.Name, item.Arguments
			message.ToolCalls = append(message.ToolCalls, call)
		default:
			return ChatResult{}, ErrProviderResponse
		}
		blocks = append(blocks, block)
	}
	message.Content = content.String()
	if message.Content == "" && len(message.ToolCalls) == 0 {
		return ChatResult{}, ErrProviderResponse
	}
	encoded, err := json.Marshal(blocks)
	if err != nil || len(encoded) > 900*1024 {
		return ChatResult{}, ErrProviderResponse
	}
	message.continuation = &providerContinuation{blocks: blocks, bytes: len(encoded)}
	return ChatResult{Message: message, InputTokens: response.Usage.Input, OutputTokens: response.Usage.Output}, nil
}
