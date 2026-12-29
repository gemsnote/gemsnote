package ai

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

// ProxyRequest describes one model round. Tool execution belongs to the client.
type ProxyRequest struct {
	ProfileID      string           `json:"profileId"`
	ProfileVersion int64            `json:"profileVersion"`
	ConversationID string           `json:"conversationId"`
	RunID          string           `json:"runId,omitempty"`
	Messages       []ProxyMessage   `json:"messages"`
	Tools          []ToolDefinition `json:"tools"`
}
type ProxyMessage struct {
	ChatMessage
	State       string `json:"state,omitempty"`
	Memory      bool   `json:"memory,omitempty"`
	MemoryScope string `json:"memoryScope,omitempty"`
}
type ProxyResult struct {
	Message      ProxyMessage   `json:"message"`
	InputTokens  int            `json:"inputTokens"`
	OutputTokens int            `json:"outputTokens"`
	History      []ProxyMessage `json:"history,omitempty"`
	Compacted    bool           `json:"compacted,omitempty"`
}
type proxyState struct {
	Binding [32]byte
	Visible [32]byte
	Blocks  []json.RawMessage
	Expires int64
}

// Proxy prepares one conversation round, summarizing history first if needed.
// Private protocol blocks are bound to the account and conversation.
func (s Profiles) Proxy(ctx context.Context, owner string, request ProxyRequest, emit func(string) error, restart ...func() error) (ProxyResult, error) {
	if !validIDs(request.ConversationID) || request.RunID != "" && !validIDs(request.RunID) || len(request.Messages) == 0 || len(request.Tools) > 16 {
		return ProxyResult{}, ErrTask
	}
	inputHistory, removedLegacyMemory := omitUnscopedReplayMemory(request.Messages)
	profile, key, err := s.credential(ctx, owner, request.ProfileID, request.ProfileVersion)
	if err != nil {
		return ProxyResult{}, err
	}
	ctx = withProviderRun(ctx, owner, request.ConversationID)
	messages := make([]ChatMessage, 0, len(inputHistory))
	forceCompaction := false
	for _, item := range inputHistory {
		message := item.ChatMessage
		if item.State != "" {
			var state proxyState
			if err = s.openProxyState(owner, profile.ID, item.State, &state); err != nil || state.Binding != continuationBinding(ctx, profile, key) || state.Visible != visibleMessageDigest(message) {
				return ProxyResult{}, ErrContextChanged
			}
			if state.Expires < time.Now().Unix() {
				forceCompaction = true
				messages = append(messages, message)
				continue
			}
			message.continuation = &providerContinuation{blocks: state.Blocks}
			raw, _ := json.Marshal(state.Blocks)
			message.continuation.bytes = len(raw)
			bindContinuation(ctx, profile, key, &message)
		}
		messages = append(messages, message)
	}
	run := request.RunID
	if run == "" {
		run = request.ConversationID
	}
	var restartStream func() error
	if len(restart) > 0 {
		restartStream = restart[0]
	}
	compactInput, compactOutput := 0, 0
	var emitSummary func(string) error
	if profile.APIStyle == "openai-chat" && strings.TrimRight(profile.BaseURL, "/") == clineChatBaseURL {
		// Consume Cline's stream internally. Summary text belongs to memory
		// and must never be emitted as part of the assistant's answer.
		emitSummary = func(string) error { return nil }
	}
	history, compacted, err := compactProxyHistory(ctx, inputHistory, request.Tools, profile.ContextLimit, profile.Limits.MaxOutputTokens, func(ctx context.Context, input string, output int) (string, error) {
		result, err := recoverProxyChat(ctx, func(ctx context.Context, messages []ChatMessage, output int, emit func(string) error) (ChatResult, error) {
			return s.proxyChat(ctx, owner, profile, key, run, messages, nil, output, emit)
		}, summaryMessages(input), output, profile.ContextLimit, emitSummary, nil, false)
		if err != nil {
			logProxyProviderFailure(ctx, profile, "context_summary", err)
			return "", err
		}
		if len(result.Message.ToolCalls) > 0 {
			return "", ErrCompaction
		}
		compactInput += result.InputTokens
		compactOutput += result.OutputTokens
		return result.Message.Content, nil
	}, forceCompaction)
	if err != nil {
		return ProxyResult{}, err
	}
	if compacted {
		messages = make([]ChatMessage, 0, len(history))
		for _, item := range history {
			message := item.ChatMessage
			if item.State != "" {
				var state proxyState
				if err = s.openProxyState(owner, profile.ID, item.State, &state); err != nil {
					return ProxyResult{}, err
				}
				message.continuation = &providerContinuation{blocks: state.Blocks}
				raw, _ := json.Marshal(state.Blocks)
				message.continuation.bytes = len(raw)
				bindContinuation(ctx, profile, key, &message)
			}
			messages = append(messages, message)
		}
	}
	result, err := recoverProxyChat(ctx, func(ctx context.Context, messages []ChatMessage, output int, emit func(string) error) (ChatResult, error) {
		return s.proxyChat(ctx, owner, profile, key, run, messages, request.Tools, output, emit)
	}, messages, profile.Limits.MaxOutputTokens, profile.ContextLimit, emit, restartStream, true)
	if err != nil {
		logProxyProviderFailure(ctx, profile, "conversation", err)
		return ProxyResult{}, err
	}
	output := ProxyResult{Message: ProxyMessage{ChatMessage: result.Message}, InputTokens: result.InputTokens + compactInput, OutputTokens: result.OutputTokens + compactOutput, Compacted: compacted || removedLegacyMemory}
	if output.Compacted {
		output.History = history
	}
	if private := result.Message.continuation; private != nil {
		state := proxyState{Binding: continuationBinding(ctx, profile, key), Visible: visibleMessageDigest(result.Message), Blocks: private.blocks, Expires: time.Now().Add(24 * time.Hour).Unix()}
		output.Message.State, err = s.sealProxyState(owner, profile.ID, state)
	}
	return output, err
}

func omitUnscopedReplayMemory(history []ProxyMessage) ([]ProxyMessage, bool) {
	// A request ending at a user turn may be an older client's edit or resend.
	// Only a scoped summary can safely be carried across that boundary.
	last := len(history) - 1
	if last < 1 || history[last].Role != "user" || history[last].Memory {
		return history, false
	}
	start := last
	for start > 0 && history[start-1].Memory && history[start-1].MemoryScope == "" {
		start--
	}
	if start == last {
		return history, false
	}
	return append(history[:start:start], history[last]), true
}

func logProxyProviderFailure(ctx context.Context, profile Profile, stage string, err error) {
	var diagnostic providerResponseDiagnostic
	var reason string
	switch {
	case errors.As(err, &diagnostic):
		reason = string(diagnostic)
	case errors.Is(err, ErrProvider):
		reason = ErrProvider.Error()
	case errors.Is(err, ErrProviderResponse):
		reason = ErrProviderResponse.Error()
	default:
		return
	}
	providerDiagnosticLogger.WarnContext(ctx, "AI proxy model round failed", "stage", stage, "protocol", profile.APIStyle, "reason", reason)
}

func (s Profiles) sealProxyState(owner, profile string, state proxyState) (string, error) {
	aead, err := s.Keys.aead(s.Keys.Active)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(state)
	if err != nil || len(raw) > 1024*1024 {
		return "", ErrProviderResponse
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := aead.Seal(nonce, nonce, raw, []byte("ai-proxy:"+owner+":"+profile))
	return s.Keys.Active + "." + base64.RawURLEncoding.EncodeToString(sealed), nil
}
func (s Profiles) openProxyState(owner, profile, token string, state *proxyState) error {
	if len(token) > 1500000 {
		return ErrContextChanged
	}
	var version, encoded string
	for i, c := range token {
		if c == '.' {
			version, encoded = token[:i], token[i+1:]
			break
		}
	}
	aead, err := s.Keys.aead(version)
	if err != nil {
		return ErrContextChanged
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(raw) < aead.NonceSize() {
		return ErrContextChanged
	}
	plain, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte("ai-proxy:"+owner+":"+profile))
	if err != nil || json.Unmarshal(plain, state) != nil {
		return ErrContextChanged
	}
	return nil
}
