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
	Messages       []ProxyMessage   `json:"messages"`
	Tools          []ToolDefinition `json:"tools"`
}
type ProxyMessage struct {
	ChatMessage
	State string `json:"state,omitempty"`
}
type ProxyResult struct {
	Message      ProxyMessage `json:"message"`
	InputTokens  int          `json:"inputTokens"`
	OutputTokens int          `json:"outputTokens"`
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
	if !validIDs(request.ConversationID) || len(request.Messages) == 0 || len(request.Messages) > 100 || len(request.Tools) > 16 {
		return ProxyResult{}, ErrTask
	}
	profile, key, err := s.credential(ctx, owner, request.ProfileID, request.ProfileVersion)
	if err != nil {
		return ProxyResult{}, err
	}
	ctx = withProviderRun(ctx, owner, request.ConversationID)
	messages := make([]ChatMessage, 0, len(request.Messages))
	for _, item := range request.Messages {
		message := item.ChatMessage
		if item.State != "" {
			var state proxyState
			if err = s.openProxyState(owner, profile.ID, item.State, &state); err != nil || state.Expires < time.Now().Unix() || state.Binding != continuationBinding(ctx, profile, key) || state.Visible != visibleMessageDigest(message) {
				return ProxyResult{}, ErrContextChanged
			}
			message.continuation = &providerContinuation{blocks: state.Blocks}
			raw, _ := json.Marshal(state.Blocks)
			message.continuation.bytes = len(raw)
			bindContinuation(ctx, profile, key, &message)
		}
		messages = append(messages, message)
	}
	size, err := encodedContextSize(messages, request.Tools)
	limits := s.Limits.effective()
	if err != nil || size > min(profile.ContextLimit*3, limits.MaxInputTokens*3) {
		return ProxyResult{}, ErrTaskLimit
	}
	result, err := chatWithEvents(ctx, s.Policy, profile, key, messages, request.Tools, limits.MaxResponseTokens, emit)
	if err != nil {
		return ProxyResult{}, err
	}
	output := ProxyResult{Message: ProxyMessage{ChatMessage: result.Message}, InputTokens: result.InputTokens, OutputTokens: result.OutputTokens}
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
		return "", ErrTaskLimit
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
