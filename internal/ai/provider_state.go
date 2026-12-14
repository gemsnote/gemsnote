package ai

import (
	"context"
	"crypto/sha256"
	"encoding/json"
)

type providerRunKey struct{}
type providerSessionKey struct{}
type providerRunScope struct{ Owner, Run string }

// Only the engine creates this scope, after claiming the authoritative task.
func withProviderRun(ctx context.Context, owner, run string) context.Context {
	return context.WithValue(ctx, providerRunKey{}, providerRunScope{Owner: owner, Run: run})
}
func withProviderSession(ctx context.Context, session string) context.Context {
	return context.WithValue(ctx, providerSessionKey{}, session)
}

// This value exists only between model rounds in one worker. Unexported fields
// cannot be decoded from model JSON or persisted through neutral ChatMessage.
type providerContinuation struct {
	binding [32]byte
	visible [32]byte
	wire    [32]byte
	blocks  []json.RawMessage
	bytes   int
}

func (*providerContinuation) String() string { return "[private provider continuation]" }

func continuationBinding(ctx context.Context, p Profile, key string) [32]byte {
	scope, _ := ctx.Value(providerRunKey{}).(providerRunScope)
	version := p.contextVersion
	if version == 0 {
		version = p.Version
	}
	encoded, _ := json.Marshal(struct {
		Scope                             providerRunScope
		ID, Style, Model, Base, Reasoning string
		Version                           int64
		Credential                        [32]byte
	}{scope, p.ID, p.APIStyle, p.Model, p.BaseURL, p.Reasoning, version, sha256.Sum256([]byte(key))})
	return sha256.Sum256(encoded)
}
func visibleMessageDigest(message ChatMessage) [32]byte {
	encoded, _ := json.Marshal(message)
	return sha256.Sum256(encoded)
}
func bindContinuation(ctx context.Context, p Profile, key string, message *ChatMessage) {
	if message.continuation == nil {
		return
	}
	message.continuation.binding = continuationBinding(ctx, p, key)
	message.continuation.visible = visibleMessageDigest(*message)
	encoded, _ := json.Marshal(message.continuation.blocks)
	message.continuation.wire = sha256.Sum256(encoded)
}
func (state *providerContinuation) permits(ctx context.Context, p Profile, key string, message ChatMessage) bool {
	if state == nil {
		return false
	}
	encoded, err := json.Marshal(state.blocks)
	if err != nil || state.wire != sha256.Sum256(encoded) {
		return false
	}
	return (usesOpenAIResponses(p) || (p.APIStyle == "anthropic-messages" && p.Reasoning != "" && p.Reasoning != "off")) &&
		state.binding == continuationBinding(ctx, p, key) && state.visible == visibleMessageDigest(message)
}

// Budget the encoded opaque state too. It is intentionally excluded from the
// neutral JSON shape, but cannot become an unaccounted input-budget bypass.
func encodedContextSize(messages []ChatMessage, tools []ToolDefinition) (int, error) {
	encoded, err := json.Marshal(map[string]interface{}{"messages": messages, "tools": tools})
	if err != nil {
		return 0, err
	}
	size := len(encoded)
	for _, message := range messages {
		if message.continuation != nil {
			size += message.continuation.bytes
		}
	}
	return size, nil
}
