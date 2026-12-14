package ai

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
)

func (s Profiles) StreamChat(ctx context.Context, owner, id string, version int64, messages []ChatMessage, tools []ToolDefinition, limit int, emit func(string) error) (ChatResult, error) {
	p, key, err := s.credential(ctx, owner, id, version)
	if err != nil {
		return ChatResult{}, err
	}
	return chatWithEvents(ctx, s.Policy, p, key, messages, tools, limit, emit)
}

// readChatStream handles only native deltas, never text-encoded commands.
// No proposal is executable until the stream closes with a valid finish reason.
func readChatStream(body io.Reader, emit func(string) error) (ChatResult, error) {
	limited := &io.LimitedReader{R: body, N: 2*1024*1024 + 1}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	result := ChatResult{Message: ChatMessage{Role: "assistant"}}
	finish := ""
	done := false
	calls := map[int]*ToolCall{}
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			done = true
			break
		}
		var chunk struct {
			Error   json.RawMessage `json:"error"`
			Choices []struct {
				Index int `json:"index"`
				Delta struct {
					Role      string `json:"role"`
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage struct {
				Input  int `json:"prompt_tokens"`
				Output int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil || len(chunk.Choices) > 1 {
			return ChatResult{}, providerResponseDiagnostic("invalid_chunk")
		}
		if len(chunk.Error) != 0 && string(chunk.Error) != "null" {
			return ChatResult{}, providerResponseDiagnostic("provider_error_event")
		}
		if chunk.Usage.Input > 0 {
			result.InputTokens = chunk.Usage.Input
		}
		if chunk.Usage.Output > 0 {
			result.OutputTokens = chunk.Usage.Output
		}
		for _, choice := range chunk.Choices {
			if choice.Index != 0 || choice.Delta.Role != "" && choice.Delta.Role != "assistant" {
				return ChatResult{}, providerResponseDiagnostic("invalid_choice")
			}
			if choice.Delta.Content != "" {
				if finish != "" {
					return ChatResult{}, providerResponseDiagnostic("text_after_finish")
				}
				result.Message.Content += choice.Delta.Content
				if err := emit(choice.Delta.Content); err != nil {
					return ChatResult{}, err
				}
			}
			for _, part := range choice.Delta.ToolCalls {
				if part.Index < 0 || part.Index >= 16 || finish != "" {
					return ChatResult{}, providerResponseDiagnostic("invalid_tool_delta")
				}
				call := calls[part.Index]
				if call == nil {
					call = &ToolCall{}
					calls[part.Index] = call
				}
				call.ID += part.ID
				call.Type += part.Type
				call.Function.Name += part.Function.Name
				call.Function.Arguments += part.Function.Arguments
			}
			if choice.FinishReason != nil {
				finish = *choice.FinishReason
			}
		}
	}
	switch {
	case limited.N <= 0:
		return ChatResult{}, providerResponseDiagnostic("stream_size_limit")
	case scanner.Err() != nil:
		return ChatResult{}, providerResponseDiagnostic("stream_read_failed")
	case finish == "length":
		return ChatResult{}, providerOutputTruncated
	case finish == "content_filter":
		return ChatResult{}, providerResponseDiagnostic("content_filtered")
	case !done:
		return ChatResult{}, providerResponseDiagnostic("missing_stream_end")
	case finish != "stop" && finish != "tool_calls":
		return ChatResult{}, providerResponseDiagnostic("unsupported_finish_reason")
	}
	for i := 0; i < len(calls); i++ {
		call := calls[i]
		if call == nil || call.ID == "" || call.Type != "function" || !json.Valid([]byte(call.Function.Arguments)) {
			return ChatResult{}, providerResponseDiagnostic("invalid_tool_call")
		}
		result.Message.ToolCalls = append(result.Message.ToolCalls, *call)
	}
	if finish == "tool_calls" && len(calls) == 0 {
		return ChatResult{}, providerResponseDiagnostic("missing_tool_call")
	}
	return result, nil
}
