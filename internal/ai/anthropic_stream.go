package ai

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"
)

func readAnthropicStream(body io.Reader, emit func(string) error) (ChatResult, error) {
	return readAnthropicStreamMode(body, emit, false)
}

// Native private blocks are accumulated only in explicitly enabled mode. They
// never enter emit. All blocks must close and the message must finish before a
// tool call or signed continuation becomes available to the engine.
func readAnthropicStreamMode(body io.Reader, emit func(string) error, thinking bool) (ChatResult, error) {
	limited := &io.LimitedReader{R: body, N: 2*1024*1024 + 1}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	result := ChatResult{Message: ChatMessage{Role: "assistant"}}
	type contentState struct {
		block                      anthropicBlock
		raw                        map[string]json.RawMessage
		partial                    string
		hadDelta, signatureStarted bool
	}
	blocks := []contentState{}
	encoded := []json.RawMessage{}
	active := -1
	started, stopping, done := false, false, false
	reason, event := "", ""
	data := []string{}
	consume := func() error {
		if len(data) == 0 {
			event = ""
			return nil
		}
		var frame struct {
			Type    string `json:"type"`
			Index   *int   `json:"index"`
			Message struct {
				Type    string            `json:"type"`
				Role    string            `json:"role"`
				Content []json.RawMessage `json:"content"`
				Usage   anthropicUsage    `json:"usage"`
			} `json:"message"`
			Block json.RawMessage `json:"content_block"`
			Delta struct {
				Type       string  `json:"type"`
				Text       *string `json:"text"`
				Thinking   *string `json:"thinking"`
				Signature  *string `json:"signature"`
				Partial    *string `json:"partial_json"`
				StopReason string  `json:"stop_reason"`
			} `json:"delta"`
			Usage anthropicUsage `json:"usage"`
		}
		raw := strings.Join(data, "\n")
		data = nil
		if !utf8.ValidString(raw) || json.Unmarshal([]byte(raw), &frame) != nil || (event != "" && event != frame.Type) || done {
			return ErrProviderResponse
		}
		event = ""
		switch frame.Type {
		case "ping":
			return nil
		case "error":
			return ErrProvider
		case "message_start":
			if started || frame.Message.Type != "message" || frame.Message.Role != "assistant" || len(frame.Message.Content) != 0 || !frame.Message.Usage.valid() {
				return ErrProviderResponse
			}
			started = true
			result.InputTokens = frame.Message.Usage.Input + frame.Message.Usage.CachedRead + frame.Message.Usage.CachedWrite
			result.OutputTokens = frame.Message.Usage.Output
		case "content_block_start":
			if !started || stopping || active != -1 || frame.Index == nil || *frame.Index != len(blocks) || len(blocks) >= 32 {
				return ErrProviderResponse
			}
			var block anthropicBlock
			var fields map[string]json.RawMessage
			if json.Unmarshal(frame.Block, &block) != nil || json.Unmarshal(frame.Block, &fields) != nil || fields == nil {
				return ErrProviderResponse
			}
			switch block.Type {
			case "text":
			case "tool_use":
				if block.ID == "" || block.Name == "" || !jsonObject(block.Input) {
					return ErrProviderResponse
				}
			case "thinking":
				if !thinking || block.Thinking == nil {
					return ErrProviderResponse
				}
			case "redacted_thinking":
				if !thinking || block.Data == "" {
					return ErrProviderResponse
				}
			default:
				return ErrProviderResponse
			}
			active = *frame.Index
			blocks = append(blocks, contentState{block: block, raw: fields, signatureStarted: block.Signature != ""})
			if block.Type == "text" && block.Text != "" {
				result.Message.Content += block.Text
				if err := emit(block.Text); err != nil {
					return err
				}
			}
		case "content_block_delta":
			if frame.Index == nil || active < 0 || *frame.Index != active || stopping {
				return ErrProviderResponse
			}
			block := &blocks[active]
			switch {
			case block.block.Type == "text" && frame.Delta.Type == "text_delta" && frame.Delta.Text != nil:
				block.block.Text += *frame.Delta.Text
				result.Message.Content += *frame.Delta.Text
				if *frame.Delta.Text != "" {
					if err := emit(*frame.Delta.Text); err != nil {
						return err
					}
				}
			case block.block.Type == "tool_use" && frame.Delta.Type == "input_json_delta" && frame.Delta.Partial != nil:
				block.partial += *frame.Delta.Partial
				block.hadDelta = true
			case block.block.Type == "thinking" && frame.Delta.Type == "thinking_delta" && frame.Delta.Thinking != nil && !block.signatureStarted:
				*block.block.Thinking += *frame.Delta.Thinking
			case block.block.Type == "thinking" && frame.Delta.Type == "signature_delta" && frame.Delta.Signature != nil:
				block.block.Signature += *frame.Delta.Signature
				block.signatureStarted = true
			default:
				return ErrProviderResponse
			}
		case "content_block_stop":
			if frame.Index == nil || active < 0 || *frame.Index != active || stopping {
				return ErrProviderResponse
			}
			block := &blocks[active]
			setString := func(name, value string) { block.raw[name], _ = json.Marshal(value) }
			switch block.block.Type {
			case "text":
				setString("text", block.block.Text)
			case "tool_use":
				input := string(block.block.Input)
				if block.hadDelta {
					input = block.partial
				}
				if !jsonObject([]byte(input)) {
					return ErrProviderResponse
				}
				block.raw["input"] = json.RawMessage(input)
			case "thinking":
				if block.block.Signature == "" {
					return ErrProviderResponse
				}
				setString("thinking", *block.block.Thinking)
				setString("signature", block.block.Signature)
			}
			complete, err := json.Marshal(block.raw)
			if err != nil {
				return ErrProviderResponse
			}
			encoded = append(encoded, complete)
			active = -1
		case "message_delta":
			if !started || active != -1 || !frame.Usage.valid() {
				return ErrProviderResponse
			}
			stopping = true
			if frame.Delta.StopReason != "" {
				if reason != "" {
					return ErrProviderResponse
				}
				reason = frame.Delta.StopReason
			}
			if frame.Usage.Output > 0 {
				result.OutputTokens = frame.Usage.Output
			}
		case "message_stop":
			if !started || !stopping || active != -1 {
				return ErrProviderResponse
			}
			done = true
		default:
			return ErrProviderResponse
		}
		return nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if err := consume(); err != nil {
				return ChatResult{}, err
			}
			if done {
				break
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		}
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if scanner.Err() != nil || limited.N <= 0 || !done {
		return ChatResult{}, ErrProviderResponse
	}
	complete, err := parseAnthropicBlocks(encoded, thinking)
	if err != nil || !validAnthropicStop(reason, len(complete.Message.ToolCalls)) || complete.Message.Content != result.Message.Content {
		return ChatResult{}, ErrProviderResponse
	}
	complete.InputTokens = result.InputTokens
	complete.OutputTokens = result.OutputTokens
	return complete, nil
}
