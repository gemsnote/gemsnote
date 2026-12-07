package ai

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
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
	State  string `json:"state,omitempty"`
	Memory bool   `json:"memory,omitempty"`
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

// Proxy performs exactly one provider call. Private protocol blocks are returned
// as an authenticated opaque continuation, bound to the account and conversation.
func (s Profiles) Proxy(ctx context.Context, owner string, request ProxyRequest, emit func(string) error) (ProxyResult, error) {
	if !validIDs(request.ConversationID) || request.RunID != "" && !validIDs(request.RunID) || len(request.Messages) == 0 || len(request.Tools) > 16 {
		return ProxyResult{}, ErrTask
	}
	profile, key, err := s.credential(ctx, owner, request.ProfileID, request.ProfileVersion)
	if err != nil {
		return ProxyResult{}, err
	}
	ctx = withProviderRun(ctx, owner, request.ConversationID)
	messages := make([]ChatMessage, 0, len(request.Messages))
	forceCompaction := false
	for _, item := range request.Messages {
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
	compactInput, compactOutput := 0, 0
	history, compacted, err := compactProxyHistory(ctx, request.Messages, request.Tools, profile.ContextLimit, profile.Limits.MaxOutputTokens, func(ctx context.Context, input string, output int) (string, error) {
		result, err := s.proxyChat(ctx, owner, profile, key, run, []ChatMessage{{Role: "system", Content: compactionInstructions}, {Role: "user", Content: input}}, nil, output, nil)
		if err != nil {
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
	result, err := s.proxyChat(ctx, owner, profile, key, run, messages, request.Tools, profile.Limits.MaxOutputTokens, emit)
	if err != nil {
		return ProxyResult{}, err
	}
	output := ProxyResult{Message: ProxyMessage{ChatMessage: result.Message}, InputTokens: result.InputTokens + compactInput, OutputTokens: result.OutputTokens + compactOutput, Compacted: compacted}
	if compacted {
		output.History = history
	}
	if private := result.Message.continuation; private != nil {
		state := proxyState{Binding: continuationBinding(ctx, profile, key), Visible: visibleMessageDigest(result.Message), Blocks: private.blocks, Expires: time.Now().Add(24 * time.Hour).Unix()}
		output.Message.State, err = s.sealProxyState(owner, profile.ID, state)
	}
	return output, err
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
