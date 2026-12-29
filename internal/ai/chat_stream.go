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
	const responseLimit = 2 * 1024 * 1024
	// Per-token envelopes (including reasoning we don't retain) can dwarf
	// the actual answer. Bound both the wire stream and retained output.
	limited := &io.LimitedReader{R: body, N: 16*1024*1024 + 1}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	result := ChatResult{Message: ChatMessage{Role: "assistant"}}
	finish := ""
	done := false
	var content strings.Builder
	type toolDelta struct {
		id, kind, name, arguments strings.Builder
	}
	calls := map[int]*toolDelta{}
	outputSize := 0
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
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			if _, ok := err.(*json.SyntaxError); ok {
				return ChatResult{}, providerInvalidChunkJSON
			}
			return ChatResult{}, providerInvalidChunkFields
		}
		if len(chunk.Choices) > 1 {
			return ChatResult{}, providerMultipleChunkChoices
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
				outputSize += len(choice.Delta.Content)
				if outputSize > responseLimit {
					return ChatResult{}, providerStreamSizeLimit
				}
				content.WriteString(choice.Delta.Content)
				if err := emit(choice.Delta.Content); err != nil {
					return ChatResult{}, err
				}
			}
			for _, part := range choice.Delta.ToolCalls {
				if part.Index < 0 || part.Index >= 16 || finish != "" {
					return ChatResult{}, providerResponseDiagnostic("invalid_tool_delta")
				}
				outputSize += len(part.ID) + len(part.Type) + len(part.Function.Name) + len(part.Function.Arguments)
				if outputSize > responseLimit {
					return ChatResult{}, providerStreamSizeLimit
				}
				call := calls[part.Index]
				if call == nil {
					call = &toolDelta{}
					calls[part.Index] = call
				}
				call.id.WriteString(part.ID)
				call.kind.WriteString(part.Type)
				call.name.WriteString(part.Function.Name)
				call.arguments.WriteString(part.Function.Arguments)
			}
			if choice.FinishReason != nil {
				finish = *choice.FinishReason
			}
		}
	}
	switch {
	case limited.N <= 0:
		return ChatResult{}, providerStreamSizeLimit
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
		delta := calls[i]
		if delta == nil || delta.id.Len() == 0 || delta.kind.String() != "function" || !json.Valid([]byte(delta.arguments.String())) {
			return ChatResult{}, providerResponseDiagnostic("invalid_tool_call")
		}
		call := ToolCall{ID: delta.id.String(), Type: delta.kind.String()}
		call.Function.Name = delta.name.String()
		call.Function.Arguments = delta.arguments.String()
		result.Message.ToolCalls = append(result.Message.ToolCalls, call)
	}
	if finish == "tool_calls" && len(calls) == 0 {
		return ChatResult{}, providerResponseDiagnostic("missing_tool_call")
	}
	result.Message.Content = content.String()
	return result, nil
}
