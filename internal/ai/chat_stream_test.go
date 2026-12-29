package ai

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestChatStreamSeparatesWireOverheadFromOutputSize(t *testing.T) {
	chunk := `data: {"choices":[{"delta":{"reasoning_content":"` + strings.Repeat("x", 4096) + `"}}]}` + "\n\n"
	var wire bytes.Buffer
	for wire.Len() < 3*1024*1024 {
		wire.WriteString(chunk)
	}
	wire.WriteString("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	emit := func(string) error { return nil }
	result, err := readChatStream(&wire, emit)
	if err != nil || result.Message.Content != "ok" {
		t.Fatalf("result=%+v, err=%v", result, err)
	}
	textChunk := strings.Replace(chunk, "reasoning_content", "content", 1)
	_, err = readChatStream(strings.NewReader(strings.Repeat(textChunk, 600)), emit)
	if !errors.Is(err, providerStreamSizeLimit) {
		t.Fatalf("oversized answer error=%v", err)
	}
}

func TestChatStreamNativeDeltas(t *testing.T) {
	stream := `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"你"}}]}

data: {"choices":[{"index":0,"delta":{"content":"好"}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call1","type":"function","function":{"name":"propose_note_updates","arguments":"{\"title\":"}}]}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"new\"}"}}]},"finish_reason":"tool_calls"}]}

data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}

data: [DONE]

`
	var text strings.Builder
	r, err := readChatStream(strings.NewReader(stream), func(delta string) error { text.WriteString(delta); return nil })
	if err != nil || text.String() != "你好" || r.Message.Content != "你好" || len(r.Message.ToolCalls) != 1 || r.Message.ToolCalls[0].Function.Arguments != `{"title":"new"}` || r.InputTokens != 10 {
		t.Fatalf("result=%+v err=%v", r, err)
	}
	for _, bad := range []string{strings.Replace(stream, "data: [DONE]", "", 1), strings.Replace(stream, `"tool_calls"}]}`, `"length"}]}`, 1), "data: {not json}\n\ndata: [DONE]\n\n"} {
		if _, err := readChatStream(strings.NewReader(bad), func(string) error { return nil }); err == nil {
			t.Fatal("invalid/incomplete stream accepted")
		}
	}
	stop := errors.New("stop")
	if _, err := readChatStream(strings.NewReader(stream), func(string) error { return stop }); err != stop {
		t.Fatal("event delivery failure ignored", err)
	}
}
