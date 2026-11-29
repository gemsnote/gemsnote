package ai

import (
	"crypto/sha256"
	"fmt"
	"html"
	"io"
	"sort"
	"strings"
	"unicode/utf8"

	xhtml "golang.org/x/net/html"
)

type RichTextNode struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}
type RichTextDocument struct {
	ID            string         `json:"id"`
	Nodes         []RichTextNode `json:"nodes"`
	AppendAllowed bool           `json:"appendAllowed"`
}
type RichTextBlock struct {
	Type  string   `json:"type"`
	Text  *string  `json:"text,omitempty"`
	Level int      `json:"level,omitempty"`
	Items []string `json:"items,omitempty"`
}
type RichTextEdit struct {
	Operation string         `json:"operation"`
	NodeID    string         `json:"nodeId"`
	Text      *string        `json:"text,omitempty"`
	Block     *RichTextBlock `json:"block,omitempty"`
}
type RichTextChange struct {
	Operation string `json:"operation"`
	NodeID    string `json:"nodeId"`
	Kind      string `json:"kind,omitempty"`
	Before    string `json:"before"`
	After     string `json:"after"`
}
type richTextSpan struct {
	start, end int
	node       RichTextNode
}
type richTextSource struct {
	document RichTextDocument
	spans    []richTextSpan
	appendAt int
}

func richTextSourceFor(n NoteSnapshot) (richTextSource, error) {
	var result richTextSource
	if n.Markdown || len(n.Content) > 1024*1024 || !utf8.ValidString(n.Content) || strings.ContainsRune(n.Content, 0) {
		return result, ErrTask
	}
	seed := fmt.Sprintf("%s:%d:%s", n.NoteID, n.USN, ContentDigest(n.Content))
	id := func(kind string, start, end int) string {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%d", seed, kind, start, end)))
		return fmt.Sprintf("rt_%x", sum[:12])
	}
	result.document = RichTextDocument{ID: id("document", 0, len(n.Content)), Nodes: []RichTextNode{}, AppendAllowed: true}
	result.appendAt = len(n.Content)
	type ancestor struct {
		tag     string
		blocked bool
	}
	stack := []ancestor{}
	blocked := func() bool {
		for _, a := range stack {
			if a.blocked {
				return true
			}
		}
		return false
	}
	forbidden := func(tag string) bool {
		switch tag {
		case "script", "style", "textarea", "title", "select", "option", "iframe", "object", "embed", "svg", "math", "template", "noscript", "xmp", "plaintext", "noembed", "noframes":
			return true
		}
		return false
	}
	void := func(tag string) bool {
		switch tag {
		case "area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr":
			return true
		}
		return false
	}
	z := xhtml.NewTokenizer(strings.NewReader(n.Content))
	z.SetMaxBuf(1024*1024 + 1)
	offset := 0
	hasBodyEnd := false
	for {
		token := z.Next()
		raw := string(z.Raw())
		start := offset
		offset += len(raw)
		switch token {
		case xhtml.ErrorToken:
			if z.Err() != io.EOF {
				return richTextSource{}, ErrTask
			}
			result.document.AppendAllowed = hasBodyEnd || !blocked()
			return result, nil
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			name, more := z.TagName()
			tag := strings.ToLower(string(name))
			isBlocked := forbidden(tag)
			for more {
				key, value, next := z.TagAttr()
				more = next
				if strings.EqualFold(string(key), "contenteditable") && strings.EqualFold(string(value), "false") {
					isBlocked = true
				}
			}
			if (token == xhtml.StartTagToken || (token == xhtml.SelfClosingTagToken && tag != "svg" && tag != "math")) && !void(tag) {
				stack = append(stack, ancestor{tag, isBlocked})
				if len(stack) > 256 {
					return richTextSource{}, ErrTaskLimit
				}
			}
		case xhtml.EndTagToken:
			name, _ := z.TagName()
			tag := strings.ToLower(string(name))
			if tag == "body" && !hasBodyEnd && !blocked() {
				result.appendAt = start
				hasBodyEnd = true
			}
			for i := len(stack) - 1; i >= 0; i-- {
				if stack[i].tag == tag {
					stack = stack[:i]
					break
				}
			}
		case xhtml.TextToken:
			if blocked() {
				continue
			}
			text := html.UnescapeString(raw)
			if strings.TrimSpace(text) == "" {
				continue
			}
			node := RichTextNode{ID: id("text", start, offset), Text: text}
			result.spans = append(result.spans, richTextSpan{start, offset, node})
			result.document.Nodes = append(result.document.Nodes, node)
			if len(result.spans) > 5000 {
				return richTextSource{}, ErrTaskLimit
			}
		}
	}
}
func richTextPlainValid(text string) bool {
	return utf8.RuneCountInString(text) <= 20000 && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}
func renderRichTextBlock(block RichTextBlock) (string, string, error) {
	if block.Type == "bulletList" || block.Type == "numberedList" {
		if block.Text != nil || block.Level != 0 || len(block.Items) == 0 || len(block.Items) > 100 {
			return "", "", ErrTask
		}
		tag := "ul"
		if block.Type == "numberedList" {
			tag = "ol"
		}
		var out strings.Builder
		out.WriteString("<" + tag + ">")
		for _, text := range block.Items {
			if !richTextPlainValid(text) {
				return "", "", ErrTask
			}
			out.WriteString("<li>" + html.EscapeString(text) + "</li>")
			if out.Len() > 1024*1024 {
				return "", "", ErrTaskLimit
			}
		}
		out.WriteString("</" + tag + ">")
		return out.String(), strings.Join(block.Items, "\n"), nil
	}
	if block.Text == nil || !richTextPlainValid(*block.Text) || len(block.Items) > 0 {
		return "", "", ErrTask
	}
	text := html.EscapeString(*block.Text)
	if block.Type != "heading" && block.Level != 0 {
		return "", "", ErrTask
	}
	switch block.Type {
	case "paragraph":
		return "<p>" + text + "</p>", *block.Text, nil
	case "heading":
		if block.Level < 1 || block.Level > 6 {
			return "", "", ErrTask
		}
		tag := fmt.Sprintf("h%d", block.Level)
		return "<" + tag + ">" + text + "</" + tag + ">", *block.Text, nil
	case "quote":
		return "<blockquote><p>" + text + "</p></blockquote>", *block.Text, nil
	case "code":
		return "<pre><code>" + text + "</code></pre>", *block.Text, nil
	}
	return "", "", ErrTask
}

func planRichText(n NoteSnapshot, edits []RichTextEdit) (string, []RichTextChange, error) {
	if len(edits) == 0 || len(edits) > 40 {
		return "", nil, ErrTask
	}
	source, err := richTextSourceFor(n)
	if err != nil {
		return "", nil, err
	}
	byID := map[string]richTextSpan{}
	for _, span := range source.spans {
		byID[span.node.ID] = span
	}
	type replacement struct {
		start, end int
		html       string
	}
	replacements := []replacement{}
	changes := []RichTextChange{}
	seen := map[string]bool{}
	var appendHTML strings.Builder
	for _, edit := range edits {
		switch edit.Operation {
		case "replaceText":
			span, ok := byID[edit.NodeID]
			if !ok || seen[edit.NodeID] || edit.Text == nil || edit.Block != nil || !richTextPlainValid(*edit.Text) {
				return "", nil, ErrTask
			}
			seen[edit.NodeID] = true
			replacements = append(replacements, replacement{span.start, span.end, html.EscapeString(*edit.Text)})
			changes = append(changes, RichTextChange{Operation: edit.Operation, NodeID: edit.NodeID, Before: span.node.Text, After: *edit.Text})
		case "appendBlock":
			if edit.NodeID != source.document.ID || !source.document.AppendAllowed || edit.Text != nil || edit.Block == nil {
				return "", nil, ErrTask
			}
			rendered, text, err := renderRichTextBlock(*edit.Block)
			if err != nil {
				return "", nil, err
			}
			appendHTML.WriteString(rendered)
			if appendHTML.Len() > 1024*1024 {
				return "", nil, ErrTaskLimit
			}
			changes = append(changes, RichTextChange{Operation: edit.Operation, NodeID: edit.NodeID, Kind: edit.Block.Type, After: text})
		default:
			return "", nil, ErrTask
		}
	}
	if appendHTML.Len() > 0 {
		replacements = append(replacements, replacement{source.appendAt, source.appendAt, appendHTML.String()})
	}
	sort.Slice(replacements, func(i, j int) bool { return replacements[i].start < replacements[j].start })
	var out strings.Builder
	last := 0
	for _, part := range replacements {
		if part.start < last {
			return "", nil, ErrTask
		}
		if out.Len()+part.start-last+len(part.html) > 1024*1024 {
			return "", nil, ErrTaskLimit
		}
		out.WriteString(n.Content[last:part.start])
		out.WriteString(part.html)
		last = part.end
	}
	out.WriteString(n.Content[last:])
	if out.Len() > 1024*1024 {
		return "", nil, ErrTaskLimit
	}
	return out.String(), changes, nil
}

// ValidateRichTextProposal is repeated at task completion, approval and in the
// transactional writer. The stored complete HTML must match its structured plan.
func ValidateRichTextProposal(before NoteSnapshot, after Proposal) error {
	if before.Markdown {
		if len(after.RichTextEdits) > 0 || len(after.RichTextChanges) > 0 {
			return ErrTask
		}
		return nil
	}
	if len(after.RichTextEdits) == 0 {
		if after.Content != before.Content || len(after.RichTextChanges) > 0 {
			return ErrTask
		}
		return nil
	}
	if after.Transfer != nil {
		return ErrTask
	}
	content, changes, err := planRichText(before, after.RichTextEdits)
	if err != nil {
		return err
	}
	if content != after.Content || digest(changes) != digest(after.RichTextChanges) {
		return ErrTask
	}
	return nil
}
