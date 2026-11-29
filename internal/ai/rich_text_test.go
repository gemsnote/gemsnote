package ai

import (
	"strings"
	"testing"
)

func richString(value string) *string { return &value }
func TestRichTextPlanPreservesUntouchedSource(t *testing.T) {
	n := NoteSnapshot{NoteID: "507f1f77bcf86cd799439011", USN: 7, Content: "<div class='old'>\r\n<p style=\"color:green\">Hello &amp; <strong>世界😀</strong></p><img src=\"/api2/image?fileId=managed\"><script>DO_NOT_EDIT()</script><!-- keep --></div>"}
	source, err := richTextSourceFor(n)
	if err != nil || len(source.document.Nodes) != 2 || source.document.Nodes[0].Text != "Hello & " || source.document.Nodes[1].Text != "世界😀" {
		t.Fatal("incorrect editable nodes", err)
	}
	edits := []RichTextEdit{
		{Operation: "replaceText", NodeID: source.document.Nodes[1].ID, Text: richString("新世界 <img src='outside'>")},
		{Operation: "appendBlock", NodeID: source.document.ID, Block: &RichTextBlock{Type: "heading", Level: 2, Text: richString("New heading")}},
		{Operation: "appendBlock", NodeID: source.document.ID, Block: &RichTextBlock{Type: "bulletList", Items: []string{"one & two", "<script>literal</script>"}}},
	}
	content, changes, err := planRichText(n, edits)
	expected := strings.Replace(n.Content, "世界😀", "新世界 &lt;img src=&#39;outside&#39;&gt;", 1) + "<h2>New heading</h2><ul><li>one &amp; two</li><li>&lt;script&gt;literal&lt;/script&gt;</li></ul>"
	if err != nil || content != expected || len(changes) != 3 || changes[0].Before != "世界😀" || changes[0].After != *edits[0].Text {
		t.Fatal("source structure/resources changed", err)
	}
	proposal := Proposal{Content: content, RichTextEdits: edits, RichTextChanges: changes}
	if err := ValidateRichTextProposal(n, proposal); err != nil {
		t.Fatal(err)
	}
	proposal.Content += "<script>injected</script>"
	if err := ValidateRichTextProposal(n, proposal); err != ErrTask {
		t.Fatal("unplanned HTML accepted")
	}
	proposal.Content = content
	proposal.RichTextChanges[0].Before = "misleading diff"
	if err := ValidateRichTextProposal(n, proposal); err != ErrTask {
		t.Fatal("misleading diff accepted")
	}
}
func TestRichTextAnchorsAreVersionAndNoteBound(t *testing.T) {
	n := NoteSnapshot{NoteID: "a", USN: 1, Content: "<p>same</p>"}
	a, _ := richTextSourceFor(n)
	for _, other := range []NoteSnapshot{{NoteID: "b", USN: 1, Content: n.Content}, {NoteID: "a", USN: 2, Content: n.Content}, {NoteID: "a", USN: 1, Content: "<p>changed</p>"}} {
		if _, _, err := planRichText(other, []RichTextEdit{{Operation: "replaceText", NodeID: a.document.Nodes[0].ID, Text: richString("new")}}); err != ErrTask {
			t.Fatal("foreign/stale text anchor accepted", err)
		}
	}
}
func TestRichTextEmptyAndCompleteDocumentAppend(t *testing.T) {
	for _, body := range []string{"", "<p><br></p>", "<!DOCTYPE html><html><head><title>Keep</title></head><body><p>Old</p></body></html>"} {
		n := NoteSnapshot{Content: body}
		source, err := richTextSourceFor(n)
		if err != nil {
			t.Fatal(err)
		}
		result, _, err := planRichText(n, []RichTextEdit{{Operation: "appendBlock", NodeID: source.document.ID, Block: &RichTextBlock{Type: "paragraph", Text: richString("New")}}})
		expected := body + "<p>New</p>"
		if strings.Contains(body, "</body>") {
			expected = strings.Replace(body, "</body>", "<p>New</p></body>", 1)
		}
		if err != nil || result != expected {
			t.Fatal("incorrect document append", err)
		}
	}
}
func TestRichTextUnsupportedAreasAndInvalidOperations(t *testing.T) {
	for _, body := range []string{"<script/>hidden", "<style>hidden", "<textarea>hidden", "<plaintext>hidden", "<div contenteditable=false>hidden"} {
		source, err := richTextSourceFor(NoteSnapshot{Content: body})
		if err != nil {
			t.Fatal(err)
		}
		if len(source.document.Nodes) != 0 || source.document.AppendAllowed {
			t.Fatal("unsafe/incomplete region editable", body)
		}
	}
	n := NoteSnapshot{Content: "<p>old</p>"}
	source, _ := richTextSourceFor(n)
	valid := RichTextEdit{Operation: "replaceText", NodeID: source.document.Nodes[0].ID, Text: richString("new")}
	for _, edits := range [][]RichTextEdit{
		{}, {valid, valid}, {{Operation: "replaceText", NodeID: valid.NodeID}},
		{{Operation: "replaceHTML", NodeID: valid.NodeID, Text: richString("<img src=x>")}},
		{{Operation: "appendBlock", NodeID: source.document.ID, Block: &RichTextBlock{Type: "image", Text: richString("outside")}}},
		{{Operation: "appendBlock", NodeID: source.document.ID, Block: &RichTextBlock{Type: "heading", Level: 9, Text: richString("bad")}}},
		{{Operation: "appendBlock", NodeID: source.document.ID, Block: &RichTextBlock{Type: "paragraph", Level: 1, Text: richString("bad")}}},
	} {
		if _, _, err := planRichText(n, edits); err == nil {
			t.Fatal("invalid structured operations accepted", edits)
		}
	}
	if err := ValidateRichTextProposal(NoteSnapshot{Markdown: true}, Proposal{RichTextEdits: []RichTextEdit{valid}}); err != ErrTask {
		t.Fatal("rich operations accepted for Markdown")
	}
	if err := ValidateRichTextProposal(n, Proposal{Content: "arbitrary HTML"}); err != ErrTask {
		t.Fatal("raw rich-text overwrite accepted")
	}
}

func TestRichTextPlainLimitCountsUnicodeCharacters(t *testing.T) {
	text := strings.Repeat("字😀", 10000)
	if !richTextPlainValid(text) || richTextPlainValid(text+"a") || richTextPlainValid("invalid\x00") || richTextPlainValid(string([]byte{0xff})) {
		t.Fatal("plain text limit must count valid Unicode characters, excluding NUL")
	}
}
