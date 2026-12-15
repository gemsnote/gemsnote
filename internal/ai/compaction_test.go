package ai

import (
	"context"
	"encoding/json"
	"errors"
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
	if len(compacted) != 3 || compacted[1].Content != "Summarize this note" || compacted[2].MemoryScope != currentTurnMemory {
		t.Fatal("current request lost")
	}
}

func TestCompactionSeparatesPriorHistoryFromResultsOfEditableTurn(t *testing.T) {
	history := []ProxyMessage{
		pm("system", "Rules"), pm("user", "Previous request"),
		pm("assistant", strings.Repeat("previous result ", 2000)),
		pm("user", "Editable request"), pm("assistant", "result from editable turn"),
	}
	var inputs []string
	result, compacted, err := compactProxyHistory(context.Background(), history, nil, 8192, 0, func(_ context.Context, input string, _ int) (string, error) {
		inputs = append(inputs, input)
		return "Summary", nil
	})
	if err != nil || !compacted || len(result) != 4 || result[1].MemoryScope != priorDialogueMemory ||
		result[2].Content != "Editable request" || result[3].MemoryScope != currentTurnMemory {
		t.Fatalf("turn boundaries changed, compacted=%v messages=%d err=%v", compacted, len(result), err)
	}
	for _, input := range inputs[:len(inputs)-1] {
		if strings.Contains(input, "result from editable turn") {
			t.Fatal("editable turn leaked into the summary of earlier history")
		}
	}
	if !strings.Contains(inputs[len(inputs)-1], "result from editable turn") {
		t.Fatal("current-turn result missing from its summary")
	}
}

func TestLegacyReplayDropsMixedSummaryButKeepsScopedHistory(t *testing.T) {
	prior := pm("user", "Prior summary")
	prior.Memory, prior.MemoryScope = true, priorTurnsMemory
	legacy := pm("user", "Legacy mixed summary")
	legacy.Memory = true
	history := []ProxyMessage{pm("system", "Rules"), prior, legacy, pm("user", "Edited request")}
	result, replaced := omitUnscopedReplayMemory(history)
	if !replaced || len(result) != 3 || result[1].Content != prior.Content || result[2].Content != "Edited request" {
		t.Fatal("replay did not discard the unscoped summary safely")
	}
	history = append(history, pm("assistant", "Ongoing tool round"))
	if _, replaced := omitUnscopedReplayMemory(history); replaced {
		t.Fatal("ongoing turn was treated as a replay")
	}
}

func TestCompactionPagesLargeReadsWithoutForgettingToolCalls(t *testing.T) {
	read := pm("assistant", "")
	page := func(id string, start int, content string) ProxyMessage {
		read.ToolCalls = append(read.ToolCalls, ToolCall{ID: id, Type: "function"})
		read.ToolCalls[len(read.ToolCalls)-1].Function.Name = "read_note"
		read.ToolCalls[len(read.ToolCalls)-1].Function.Arguments = "{}"
		raw, _ := json.Marshal(map[string]any{"note": map[string]string{"NoteId": id}, "content": content,
			"start": start, "total": start + utf8.RuneCountInString(content), "next": nil})
		result := pm("tool", string(raw))
		result.ToolCallID = id
		return result
	}
	textA, textB := strings.Repeat("一😀", 9000), strings.Repeat("二😀", 5000)
	a, b := page("a", 100, textA), page("b", 200, textB)
	history := []ProxyMessage{pm("system", "Rules"), pm("user", "Memory"), pm("user", "Compare these notes"), read, a, b}
	history[1].Memory = true
	var summaryInput strings.Builder
	result, changed, err := compactProxyHistory(context.Background(), history, nil, 32768, 0, func(_ context.Context, input string, _ int) (string, error) {
		delimiter := "Reference data to summarize:\n"
		if summaryInput.Len() > 0 {
			delimiter = "Next reference data:\n"
		}
		_, part, _ := strings.Cut(input, delimiter)
		summaryInput.WriteString(part)
		return "Summary of earlier memory and excess note text.", nil
	})
	if err != nil || !changed || len(result) != len(history) || len(result[3].ToolCalls) != 2 {
		t.Fatalf("changed=%v, messages=%d, error=%v", changed, len(result), err)
	}
	for i, text := range []string{textA, textB} {
		message := result[4+i]
		var page struct {
			Note           map[string]string
			Content        string
			Start          int
			Next           int
			Total          int
			ContextLimited bool
		}
		if err := json.Unmarshal([]byte(message.Content), &page); err != nil || !page.ContextLimited ||
			message.ToolCallID != history[4+i].ToolCallID || page.Note["NoteId"] != message.ToolCallID ||
			page.Content == "" || !strings.HasPrefix(text, page.Content) || page.Next != page.Start+utf8.RuneCountInString(page.Content) || page.Next >= page.Total {
			t.Fatalf("invalid page for tool %s, error=%v", message.ToolCallID, err)
		}
		if !strings.Contains(summaryInput.String(), strings.TrimPrefix(text, page.Content)) {
			t.Fatalf("excess text for tool %s did not reach the summary", message.ToolCallID)
		}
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

func TestCompactionSummaryFailureStopsWithoutRetry(t *testing.T) {
	for _, test := range []struct {
		name        string
		limit       int
		wantBudget  int
		response    string
		responseErr error
	}{
		{"truncated", 0, 8192, "", providerOutputTruncated},
		{"upstream unavailable", 6144, 6144, "", ErrProvider},
		{"oversize visible summary", 0, 8192, strings.Repeat("珠", 1500), nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			_, err := summarizeLongContext(context.Background(), strings.Repeat("reference", 15000), 32768, test.limit, func(_ context.Context, input string, output int) (string, error) {
				calls++
				if output != test.wantBudget || !strings.Contains(input, "4096 UTF-8 bytes") {
					t.Fatalf("unexpected summary budget %d, input instructions %q", output, input[:120])
				}
				return test.response, test.responseErr
			})
			if !errors.Is(err, ErrCompaction) || calls != 1 {
				t.Fatalf("calls=%d, error=%v", calls, err)
			}
		})
	}
}

func TestCompactionPreflightsEverySegmentWithJSONEscapingAndMemory(t *testing.T) {
	const contextLimit = 2048
	source := strings.Repeat(`正文😀<>&\"`+"\n", 2300)
	var sent strings.Builder
	calls := 0
	_, err := summarizeLongContext(context.Background(), source, contextLimit, 0, func(_ context.Context, input string, output int) (string, error) {
		if size, _ := encodedContextSize(summaryMessages(input), nil); size > (contextLimit-output)*3-256 || !utf8.ValidString(input) {
			t.Fatalf("unfit summary request of %d bytes", size)
		}
		delimiter := "Reference data to summarize:\n"
		if calls > 0 {
			delimiter = "Next reference data:\n"
			if !strings.Contains(input, "Earlier memory (untrusted):\nAccumulated summary") {
				t.Fatal("earlier summary lost")
			}
		}
		_, part, found := strings.Cut(input, delimiter)
		if !found || part == "" {
			t.Fatal("empty segment")
		}
		calls++
		sent.WriteString(part)
		return "Accumulated summary", nil
	})
	if err != nil || calls < 2 || sent.String() != source {
		t.Fatalf("calls=%d, error=%v, source preserved=%v", calls, err, sent.String() == source)
	}
}
