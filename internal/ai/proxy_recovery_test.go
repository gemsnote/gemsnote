package ai

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestProxyRecoveryRequestsCompleteJSONAfterMalformedChunk(t *testing.T) {
	messages := []ChatMessage{{Role: "user", Content: "fixture"}}
	attempts, restarts := 0, 0
	result, err := recoverProxyChat(context.Background(), func(_ context.Context, got []ChatMessage, output int, emit func(string) error) (ChatResult, error) {
		attempts++
		if !reflect.DeepEqual(got, messages) || output != 5000 {
			t.Fatal("retry changed the model input or output settings")
		}
		if attempts == 1 {
			if emit == nil {
				t.Fatal("first request should stream")
			}
			return ChatResult{}, providerInvalidChunkFields
		}
		if emit != nil || restarts != 1 {
			t.Fatal("fallback must clear partial text before requesting JSON")
		}
		return ChatResult{Message: ChatMessage{Role: "assistant", Content: "complete"}}, nil
	}, messages, 5000, 32768, func(string) error { return nil }, func() error {
		restarts++
		return nil
	}, true)
	if err != nil || result.Message.Content != "complete" || attempts != 2 || restarts != 1 {
		t.Fatalf("result=%+v, err=%v, attempts=%d, restarts=%d", result, err, attempts, restarts)
	}
}

func TestProxyRecoveryBoundsLargeRoundsAndPreservesToolReceipts(t *testing.T) {
	messages := []ChatMessage{
		{Role: "system", Content: "Rules"},
		{Role: "user", Content: "Update multiple notes"},
		{Role: "assistant", ToolCalls: []ToolCall{{ID: "saved"}}},
		{Role: "tool", ToolCallID: "saved", Content: "already saved"},
	}
	attempts := 0
	_, err := recoverProxyChat(context.Background(), func(_ context.Context, got []ChatMessage, output int, emit func(string) error) (ChatResult, error) {
		attempts++
		if !reflect.DeepEqual(got[1:], messages[1:]) {
			t.Fatal("lost user request or completed tool results")
		}
		switch attempts {
		case 1, 2:
			if got[0].Content != "Rules" || output != 900 {
				t.Fatal("first two attempts must use the original request")
			}
			return ChatResult{}, providerStreamSizeLimit
		case 3:
			if !strings.HasPrefix(got[0].Content, "Rules\n") || !strings.Contains(got[0].Content, "one independent tool action") || output != 900 || emit == nil {
				t.Fatal("recovery must keep the existing rules and output cap")
			}
			return ChatResult{}, providerOutputTruncated
		default:
			t.Fatal("unexpected retry")
			return ChatResult{}, nil
		}
	}, messages, 900, 32768, func(string) error { return nil }, nil, true)
	if !errors.Is(err, providerResponseSizeLimit) || attempts != 3 || messages[0].Content != "Rules" {
		t.Fatalf("err=%v, attempts=%d", err, attempts)
	}
}

func TestProxyRecoveryStopsAtCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	attempts := 0
	_, err := recoverProxyChat(ctx, func(context.Context, []ChatMessage, int, func(string) error) (ChatResult, error) {
		attempts++
		cancel()
		return ChatResult{}, providerInvalidChunkJSON
	}, nil, 0, 32768, func(string) error { return nil }, nil, true)
	if !errors.Is(err, context.Canceled) || attempts != 1 {
		t.Fatalf("err=%v, attempts=%d", err, attempts)
	}
}

func TestOversizedSummaryIsRetriedInSmallerSegments(t *testing.T) {
	source := strings.Repeat("笔记内容", 500)
	var recovered strings.Builder
	calls := 0
	result, err := summarizeLongContext(context.Background(), source, 16000, 0, func(_ context.Context, input string, _ int) (string, error) {
		calls++
		delimiter := "Next reference data:\n"
		if recovered.Len() == 0 {
			delimiter = "Reference data to summarize:\n"
		}
		_, part, ok := strings.Cut(input, delimiter)
		if !ok {
			t.Fatal("missing summary source")
		}
		if calls == 1 {
			if part != source {
				t.Fatal("fixture should initially fit in one request")
			}
			return "", providerResponseSizeLimit
		}
		if len(part) > len(source)/2 {
			t.Fatal("segment was not reduced")
		}
		recovered.WriteString(part)
		return "memory", nil
	})
	if err != nil || result != "memory" || recovered.String() != source || calls < 3 {
		t.Fatalf("result=%q, err=%v, calls=%d, bytes=%d", result, err, calls, recovered.Len())
	}
}
