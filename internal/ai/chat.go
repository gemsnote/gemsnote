package ai

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"

	"gopkg.in/mgo.v2/bson"
)

var (
	ErrProvider            = errors.New("aiProviderUnavailable")
	ErrProviderCredentials = errors.New("aiProviderCredentialsRejected")
	ErrProviderLimit       = errors.New("aiProviderRateLimited")
	ErrProviderResponse    = errors.New("aiInvalidProviderResponse")
)

// ChatMessage is the neutral text/client-tool subset. Reasoning
// internals and signed blocks are excluded from JSON and persisted history.
// A private, task-bound continuation may exist only inside the worker loop.
type ChatMessage struct {
	Role         string     `json:"role"`
	Content      string     `json:"content"`
	ToolCalls    []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID   string     `json:"tool_call_id,omitempty"`
	continuation *providerContinuation
}
type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}
type ToolDefinition struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}
type ChatResult struct {
	Message      ChatMessage
	InputTokens  int
	OutputTokens int
}

func (s Profiles) credential(ctx context.Context, owner, id string, version int64) (Profile, string, error) {
	if !bson.IsObjectIdHex(owner) || !bson.IsObjectIdHex(id) || version < 1 {
		return Profile{}, "", ErrProfile
	}
	var p Profile
	var encrypted string
	var raw []byte
	err := s.DB.QueryRowContext(ctx, `SELECT p.id,p.model,p.base_url,p.use_proxy,p.api_style,p.reasoning,p.context_limit,p.version,p.encrypted_key,p.request_limits,CASE WHEN p.context_version=0 THEN p.version ELSE p.context_version END FROM ai_profiles p JOIN users u ON u.id=p.user_id WHERE p.user_id=$1 AND p.id=$2 AND p.version=$3 AND u.flag='A'`, owner, id, version).Scan(&p.ID, &p.Model, &p.BaseURL, &p.UseProxy, &p.APIStyle, &p.Reasoning, &p.ContextLimit, &p.Version, &encrypted, &raw, &p.contextVersion)
	if err == sql.ErrNoRows {
		return Profile{}, "", ErrConflict
	}
	if err != nil {
		return Profile{}, "", err
	}
	if err = json.Unmarshal(raw, &p.Limits); err != nil {
		return Profile{}, "", err
	}
	key, err := s.Keys.Decrypt(owner, id, encrypted)
	return p, key, err
}

func (s Profiles) Chat(ctx context.Context, owner, id string, version int64, messages []ChatMessage, tools []ToolDefinition, outputLimit int) (ChatResult, error) {
	p, key, err := s.credential(ctx, owner, id, version)
	if err != nil {
		return ChatResult{}, err
	}
	return chat(ctx, s.Policy, p, key, messages, tools, outputLimit)
}

func chat(ctx context.Context, policy OutboundPolicy, p Profile, key string, messages []ChatMessage, tools []ToolDefinition, outputLimit int) (ChatResult, error) {
	return chatWithEvents(ctx, policy, p, key, messages, tools, outputLimit, nil)
}

func chatWithEvents(ctx context.Context, policy OutboundPolicy, p Profile, key string, messages []ChatMessage, tools []ToolDefinition, outputLimit int, emit func(string) error) (ChatResult, error) {
	if !supportedAPIStyle(p.APIStyle) || len(messages) == 0 || len(tools) > 16 || outputLimit < 0 {
		return ChatResult{}, ErrProfile
	}
	// Reject unsupported model/effort combinations before any paid request.
	if normalizeReasoning(&p) != nil {
		return ChatResult{}, ErrProfile
	}
	responses := usesOpenAIResponses(p)
	for _, m := range messages {
		if (m.continuation != nil && p.APIStyle != "anthropic-messages" && !responses) || (m.Role != "system" && m.Role != "user" && m.Role != "assistant" && m.Role != "tool") {
			return ChatResult{}, ErrProfile
		}
	}
	if p.APIStyle == "anthropic-messages" {
		return anthropicChat(ctx, policy, p, key, messages, tools, outputLimit, emit)
	}
	if responses {
		return openAIResponsesChat(ctx, policy, p, key, messages, tools, outputLimit, emit)
	}
	requestBody := openAIChatBody(p, messages, tools, outputLimit, emit != nil)
	body, err := json.Marshal(requestBody)
	if err != nil || len(body) > p.ContextLimit*3 {
		return ChatResult{}, ErrProfile
	}
	response, cleanup, err := modelRequest(ctx, policy, p, key, "/chat/completions", body)
	if err != nil {
		return ChatResult{}, err
	}
	defer cleanup()
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	if isChatEventStream(reader, response.Header.Get("Content-Type")) {
		emitText := emit
		if emitText == nil {
			emitText = func(string) error { return nil }
		}
		result, err := readChatStream(reader, emitText)
		if err != nil {
			logProviderResponseDiagnostic(ctx, p, "chat_completions", err)
			if ctx.Err() != nil {
				return ChatResult{}, ctx.Err()
			}
			return ChatResult{}, err
		}
		if result.InputTokens <= 0 {
			result.InputTokens = len(body)
		}
		if result.OutputTokens <= 0 {
			result.OutputTokens = len(result.Message.Content)
			for _, call := range result.Message.ToolCalls {
				result.OutputTokens += len(call.Function.Arguments)
			}
		}
		return result, nil
	}
	reject := func(reason providerResponseDiagnostic) (ChatResult, error) {
		logProviderResponseDiagnostic(ctx, p, "chat_completions_json", reason)
		return ChatResult{}, reason
	}
	data, err := io.ReadAll(io.LimitReader(reader, 2*1024*1024+1))
	if err != nil {
		if ctx.Err() != nil {
			return ChatResult{}, ctx.Err()
		}
		return reject("response_read_failed")
	}
	if len(data) > 2*1024*1024 {
		return reject(providerResponseSizeLimit)
	}
	var result struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			Message      ChatMessage `json:"message"`
			FinishReason string      `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(data, &result) != nil {
		return reject("invalid_json")
	}
	if len(result.Error) != 0 && string(result.Error) != "null" {
		return reject("provider_error_envelope")
	}
	if len(result.Choices) != 1 {
		return reject("invalid_choice_count")
	}
	choice := result.Choices[0]
	switch choice.FinishReason {
	case "length":
		return reject(providerOutputTruncated)
	case "content_filter":
		return reject("content_filtered")
	case "stop", "tool_calls":
	default:
		return reject("unsupported_finish_reason")
	}
	if choice.Message.Role != "assistant" || len(choice.Message.ToolCalls) > 16 {
		return reject("invalid_choice")
	}
	if choice.FinishReason == "tool_calls" && len(choice.Message.ToolCalls) == 0 {
		return reject("missing_tool_call")
	}
	for _, call := range choice.Message.ToolCalls {
		if call.ID == "" || call.Type != "function" || !json.Valid([]byte(call.Function.Arguments)) {
			return reject("invalid_tool_call")
		}
	}
	if emit != nil && choice.Message.Content != "" {
		if err := emit(choice.Message.Content); err != nil {
			return ChatResult{}, err
		}
	}
	if result.Usage.Prompt <= 0 {
		result.Usage.Prompt = len(body)
	}
	if result.Usage.Completion <= 0 {
		result.Usage.Completion = len(choice.Message.Content)
		for _, call := range choice.Message.ToolCalls {
			result.Usage.Completion += len(call.Function.Arguments)
		}
	}
	return ChatResult{Message: choice.Message, InputTokens: result.Usage.Prompt, OutputTokens: result.Usage.Completion}, nil
}

// Some compatible gateways send SSE with a generic or incorrect MIME type.
// Inspect the first field without consuming the response or relaxing validation.
func isChatEventStream(reader *bufio.Reader, contentType string) bool {
	if strings.Contains(contentType, "text/event-stream") {
		return true
	}
	prefix, _ := reader.Peek(6)
	switch {
	case len(prefix) == 0:
		return false
	case prefix[0] == ':':
		return true
	default:
		return strings.HasPrefix(string(prefix), "data:") || strings.HasPrefix(string(prefix), "event:") ||
			strings.HasPrefix(string(prefix), "id:")
	}
}

func openAIChatBody(p Profile, messages []ChatMessage, tools []ToolDefinition, outputLimit int, streaming bool) map[string]interface{} {
	requestBody := map[string]interface{}{"model": p.Model, "messages": messages, "max_completion_tokens": outputLimit, "stream": streaming, "store": false}
	if outputLimit == 0 {
		delete(requestBody, "max_completion_tokens")
	}
	// DeepSeek implements Chat Completions with its own parameter set. Its
	// default thinking mode requires private reasoning_content in later tool
	// rounds, so use non-thinking mode for this neutral client-tool protocol.
	if endpoint, err := url.Parse(p.BaseURL); err == nil && endpoint.Scheme == "https" && endpoint.Hostname() == "api.deepseek.com" && endpoint.Port() == "" {
		delete(requestBody, "max_completion_tokens")
		delete(requestBody, "store")
		requestBody["max_tokens"] = outputLimit
		if outputLimit == 0 {
			delete(requestBody, "max_tokens")
		}
		requestBody["thinking"] = map[string]string{"type": "disabled"}
	}
	if p.Reasoning != "" && p.Reasoning != "default" {
		if rule := chatReasoningRule(p.Model, p.BaseURL); rule != nil && rule.wire == "enable_thinking" {
			requestBody["enable_thinking"] = p.Reasoning == "on"
		} else if _, deepSeek := requestBody["thinking"]; !deepSeek {
			requestBody["reasoning_effort"] = p.Reasoning
		}
	}
	if streaming {
		requestBody["stream_options"] = map[string]bool{"include_usage": true}
	}
	if len(tools) > 0 {
		requestBody["tools"] = tools
		if _, deepseek := requestBody["thinking"]; !deepseek {
			requestBody["parallel_tool_calls"] = false
		}
	}
	return requestBody
}
