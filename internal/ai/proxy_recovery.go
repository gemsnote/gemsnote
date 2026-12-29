package ai

import (
	"context"
	"errors"
	"strings"
)

type proxyModelCall func(context.Context, []ChatMessage, int, func(string) error) (ChatResult, error)

// Retry only model generation. The caller receives tool proposals only from a
// fully validated result, and the retry uses the same completed tool receipts.
func recoverProxyChat(ctx context.Context, call proxyModelCall, messages []ChatMessage, output, contextLimit int, emit func(string) error, restart func() error, conversation bool) (ChatResult, error) {
	result, err := call(ctx, messages, output, emit)
	if ctx.Err() != nil {
		return ChatResult{}, ctx.Err()
	}
	var diagnostic providerResponseDiagnostic
	if !errors.As(err, &diagnostic) {
		return result, err
	}
	switch diagnostic {
	case providerInvalidChunkJSON, providerInvalidChunkFields, providerMultipleChunkChoices, providerStreamSizeLimit, providerResponseSizeLimit:
	default:
		return result, err
	}

	initialErr := err
	if emit != nil {
		if restart != nil {
			if err := restart(); err != nil {
				return ChatResult{}, err
			}
		}
		// A validated JSON completion bypasses malformed SSE frames and the
		// overhead of repeating SSE metadata for every token.
		result, err = call(ctx, messages, output, nil)
		if ctx.Err() != nil {
			return ChatResult{}, ctx.Err()
		}
		if errors.Is(err, ErrProvider) {
			// Some compatible endpoints reject non-streaming requests.
			err = initialErr
		}
		if err == nil && strings.TrimSpace(result.Message.Content) == "" && len(result.Message.ToolCalls) == 0 {
			err = initialErr
		}
	}
	reduceRound := providerSizeLimit(err) || providerSizeLimit(initialErr) && errors.Is(err, providerOutputTruncated)
	if !conversation || !reduceRound {
		return result, err
	}

	// Keep the request and previous tool results intact. The model can use
	// successive client tool rounds for independent pieces of the work.
	retryMessages := append([]ChatMessage(nil), messages...)
	if len(retryMessages) == 0 || retryMessages[0].Role != "system" {
		retryMessages = append([]ChatMessage{{Role: "system"}}, retryMessages...)
	}
	retryMessages[0].Content += "\n" + compactRoundInstructions
	budget := max(1, min(2048, contextLimit/4))
	if output > 0 {
		budget = min(budget, output)
	}
	result, err = call(ctx, retryMessages, budget, quietProxyStream(emit))
	if errors.Is(err, providerOutputTruncated) || err == nil && strings.TrimSpace(result.Message.Content) == "" && len(result.Message.ToolCalls) == 0 {
		return ChatResult{}, providerResponseSizeLimit
	}
	return result, err
}

func quietProxyStream(emit func(string) error) func(string) error {
	if emit == nil {
		return nil
	}
	return func(string) error { return nil }
}

const compactRoundInstructions = "Keep this model round small. For a multi-step task, perform one independent tool action at a time, use paginated reads, and continue on the next round after receiving its result. Never repeat a completed mutation. Keep each tool call complete and preserve the existing confirmation rules. When answering in text, be concise and identify any work that remains. If an indivisible operation cannot fit, explain that it could not be completed."
