package ai

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func pm(role, text string) ProxyMessage {
	return ProxyMessage{ChatMessage: ChatMessage{Role: role, Content: text}}
}
func TestCompactionPreservesCurrentRequestAndCompleteToolPairs(t *testing.T) {
	history := []ProxyMessage{pm("system", "Authoritative instructions"), pm("user", strings.Repeat("old reference 珠玑 ", 2500)), pm("assistant", "earlier answer"), pm("user", "Move the current note after reviewing the plan")}
	calls := 0
	summarize := func(_ context.Context, text string, output int) (string, error) {
		calls++
		if strings.Contains(text, "SECRET_OPAQUE") {
			t.Fatal("private protocol state leaked to summary")
		}
		if output < 1 {
			t.Fatal("missing summary output budget")
		}
		return "Earlier work: note 507f1f77bcf86cd799439011, notebook 507f1f77bcf86cd799439012. No edits approved.", nil
	}
	tool := pm("assistant", "")
	tool.ToolCalls = []ToolCall{{ID: "read", Type: "function"}}
	tool.ToolCalls[0].Function.Name = "read_note"
	tool.ToolCalls[0].Function.Arguments = `{"noteId":"507f1f77bcf86cd799439011"}`
	result := pm("tool", "Note body")
	result.ToolCallID = "read"
	history = append(history, tool, result)
	compacted, changed, err := compactProxyHistory(context.Background(), history, nil, 8192, 1024, summarize)
	if err != nil || !changed || calls == 0 {
		t.Fatal(changed, calls, err)
	}
	if compacted[0].Content != history[0].Content || compacted[1].Role != "user" || !compacted[1].Memory || compacted[2].Content != history[3].Content {
		t.Fatalf("lost system/current request: %+v", compacted)
	}
	if compacted[len(compacted)-2].ToolCalls[0].ID != "read" || compacted[len(compacted)-1].ToolCallID != "read" {
		t.Fatal("split tool pair")
	}
	if len(history) != 6 || !strings.Contains(history[1].Content, "old reference") {
		t.Fatal("mutated original history")
	}
}
func TestCompactionSummarizesLargeCompletedToolGroupWithoutOpaqueState(t *testing.T) {
	assistant := pm("assistant", "")
	assistant.ToolCalls = []ToolCall{{ID: "lookup", Type: "function"}}
	assistant.ToolCalls[0].Function.Name = "read_note"
	assistant.ToolCalls[0].Function.Arguments = `{}`
	assistant.State = "SECRET_OPAQUE"
	result := pm("tool", strings.Repeat("正文😀", 15000))
	result.ToolCallID = "lookup"
	history := []ProxyMessage{pm("system", "Rules"), pm("user", "Summarize this note"), assistant, result}
	calls := 0
	compacted, changed, err := compactProxyHistory(context.Background(), history, nil, 4096, 512, func(_ context.Context, input string, _ int) (string, error) {
		calls++
		if strings.Contains(input, "SECRET_OPAQUE") || !utf8.ValidString(input) {
			t.Fatal("opaque state included or Unicode chunk split")
		}
		return "Note reference and completed lookup.", nil
	})
	if err != nil || !changed || calls < 2 {
		t.Fatal(changed, calls, err)
	}
	for _, item := range compacted {
		if item.Role == "tool" || len(item.ToolCalls) > 0 || item.State != "" {
			t.Fatal("large pair only partly summarized")
		}
	}
	if compacted[len(compacted)-1].Content != "Summarize this note" {
		t.Fatal("current request lost")
	}
}
func TestCompactionKeepsSmallContextAndDoesNotCallProvider(t *testing.T) {
	history := []ProxyMessage{pm("system", "Rules"), pm("user", "Hello")}
	_, changed, err := compactProxyHistory(context.Background(), history, nil, 32768, 0, func(context.Context, string, int) (string, error) {
		t.Fatal("unnecessary summary request")
		return "", nil
	})
	if changed || err != nil {
		t.Fatal(changed, err)
	}
}
func TestStaticToolSchemasDoNotCauseUnnecessarySummaryOfFreshQuestion(t *testing.T) {
	tool := ToolDefinition{Type: "function"}
	tool.Function.Name = "fixture"
	tool.Function.Description = strings.Repeat("x", 7400)
	tool.Function.Parameters = []byte(`{"type":"object"}`)
	_, changed, err := compactProxyHistory(context.Background(), []ProxyMessage{pm("system", "Rules"), pm("user", "Hello")}, []ToolDefinition{tool}, 4096, 0, func(context.Context, string, int) (string, error) {
		t.Fatal("summarized short request because of static tools")
		return "", nil
	})
	if err != nil || changed {
		t.Fatal(changed, err)
	}
}
func TestCompactionCanRefreshExpiredPrivateProtocolStateWithoutReplayingIt(t *testing.T) {
	history := []ProxyMessage{pm("system", "Rules"), pm("user", "Earlier"), pm("assistant", "Earlier reply"), pm("user", "Continue")}
	history[2].State = "opaque expired state"
	compacted, changed, err := compactProxyHistory(context.Background(), history, nil, 32768, 0, func(_ context.Context, input string, _ int) (string, error) {
		if strings.Contains(input, "opaque expired state") {
			t.Fatal("private protocol state entered summary")
		}
		return "Earlier request and reply.", nil
	}, true)
	if err != nil || !changed {
		t.Fatal(changed, err)
	}
	for _, item := range compacted {
		if item.State != "" {
			t.Fatal("expired state replayed")
		}
	}
}
func TestCompactionFailureAndCancellationRetainOriginal(t *testing.T) {
	history := []ProxyMessage{pm("system", "Rules"), pm("user", strings.Repeat("earlier", 10000)), pm("assistant", "done"), pm("user", "Continue")}
	expected := errors.New("provider down")
	if _, _, err := compactProxyHistory(context.Background(), history, nil, 4096, 0, func(context.Context, string, int) (string, error) { return "", expected }); !errors.Is(err, expected) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := compactProxyHistory(ctx, history, nil, 4096, 0, func(context.Context, string, int) (string, error) { t.Fatal("called after cancel"); return "", nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if history[len(history)-1].Content != "Continue" {
		t.Fatal("original history changed")
	}
}
func TestCompactionRejectsAnUnpairedFinalToolResult(t *testing.T) {
	result := pm("tool", strings.Repeat("x", 12000))
	result.ToolCallID = "orphan"
	if _, _, err := compactProxyHistory(context.Background(), []ProxyMessage{pm("system", "Rules"), pm("user", "Request"), result}, nil, 4096, 0, func(context.Context, string, int) (string, error) {
		t.Fatal("summarized malformed pair")
		return "", nil
	}); !errors.Is(err, ErrTask) {
		t.Fatal(err)
	}
}

func TestCompactionRetriesTruncatedSummaryWithinProfileLimit(t *testing.T) {
	for _, test := range []struct {
		name    string
		limit   int
		budgets []int
		wantErr error
	}{
		{"default", 0, []int{4096, 8192}, nil},
		{"explicit limit", 6144, []int{4096, 6144}, nil},
		{"no headroom", 1024, []int{1024}, ErrCompaction},
	} {
		t.Run(test.name, func(t *testing.T) {
			var got []int
			result, err := summarizeLongContext(context.Background(), "Synthetic note", 32768, test.limit, func(_ context.Context, _ string, output int) (string, error) {
				got = append(got, output)
				if len(got) == 1 {
					return "", providerOutputTruncated
				}
				return "Complete synthetic summary", nil
			})
			if err != test.wantErr || !slices.Equal(got, test.budgets) || (err == nil && result != "Complete synthetic summary") {
				t.Fatalf("budgets %v, result %q, err %v", got, result, err)
			}
		})
	}
}

func TestCompactionRegeneratesOversizeVisibleSummary(t *testing.T) {
	calls := 0
	result, err := summarizeLongContext(context.Background(), "Fixture data", 32768, 0, func(_ context.Context, input string, output int) (string, error) {
		calls++
		if !strings.Contains(input, "1024 visible tokens") || !strings.Contains(input, "4096 UTF-8 bytes") || output != 4096 {
			t.Fatalf("visible limit and generation budget must be separate: %d, %q", output, input)
		}
		if calls == 1 {
			return strings.Repeat("珠", 1500), nil
		}
		if !strings.Contains(input, "previous summary was too long") {
			t.Fatal("missing regeneration instruction")
		}
		return "Complete summary with note ID 123.", nil
	})
	if err != nil || calls != 2 || result != "Complete summary with note ID 123." {
		t.Fatalf("unexpected compaction result %q, calls=%d, err=%v", result, calls, err)
	}
}
