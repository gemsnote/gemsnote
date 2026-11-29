package ai

import (
	"context"
	"encoding/json"
	"io"
	"strings"
)

func scopedTools(markdown bool, scope Scope, currentBody ...bool) []ToolDefinition {
	tools := currentNoteTools(markdown)
	if !markdown && scope.Selection == nil && len(currentBody) > 0 && currentBody[0] {
		tools[1] = richTextWriteTool()
	}
	if scope.Selection != nil {
		if scope.Selection.Mode == "reference" {
			tools = currentNoteTools(false)
			tools[1].Function.Description = "Propose only title or tags. The current source selection is read-only reference; complete note content is not authorized."
		} else {
			tools[1].Function.Description = "Propose title, tags, or replacement text ONLY for the authorized current selection. The content field is a selection replacement, never a complete note. The server preserves everything outside the selection. Explicit user approval is required."
		}
	}
	if len(scope.NotebookIDs)+len(scope.SharedNoteIDs) == 0 {
		return tools
	}
	for _, definition := range []struct{ name, description, schema string }{
		{"list_notebooks", "List only the notebooks explicitly authorized for this conversation. Descendants are not implicitly included.", `{"type":"object","properties":{},"additionalProperties":false}`},
		{"search_notes", "Search authorized server notes only. Supply query or tags. query is a literal case-insensitive substring; every supplied tag must match (AND). Bodies are searched only when the user explicitly authorized them. Current note is excluded. Results have stable IDs and pagination cursors; never claim this page is the full set.", `{"type":"object","properties":{"query":{"type":"string","maxLength":200},"tags":{"type":"array","maxItems":5,"items":{"type":"string"}},"cursor":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":10}},"additionalProperties":false}`},
		{"read_note", "Read an authorized note. Content is returned only if this scope explicitly permits it, in chunks of at most 8000 Unicode characters. Use nextOffset when hasMore; never claim to have read unsent chunks. Use get_current_note for the current note.", `{"type":"object","required":["noteId"],"properties":{"noteId":{"type":"string"},"offset":{"type":"integer","minimum":0}},"additionalProperties":false}`},
	} {
		var t ToolDefinition
		t.Type = "function"
		t.Function.Name = definition.name
		t.Function.Description = definition.description
		if definition.name != "list_notebooks" {
			t.Function.Description += " Individually selected shared notes are read-only context and must never be changed or used as transfer sources."
		}
		t.Function.Parameters = json.RawMessage(definition.schema)
		tools = append(tools, t)
	}
	if scope.AllowTransfers {
		var t ToolDefinition
		t.Type = "function"
		t.Function.Name = "propose_note_transfer"
		t.Function.Description = "Propose one copy or move for explicit user approval. No note or file is changed now. Use exact server IDs. Source defaults to the current owned note; another source and the target must be in explicitly authorized notebooks. A move preserves content and identity; a copy creates an independent note without inheriting direct shares or history. Never claim the operation succeeded before user approval."
		t.Function.Parameters = json.RawMessage(`{"type":"object","required":["operation","targetNotebookId"],"properties":{"operation":{"type":"string","enum":["copy","move"]},"sourceNoteId":{"type":"string"},"targetNotebookId":{"type":"string"}},"additionalProperties":false}`)
		tools = append(tools, t)
	}
	return tools
}

func decodeTool(arguments string, value interface{}) error {
	d := json.NewDecoder(strings.NewReader(arguments))
	d.DisallowUnknownFields()
	if strings.TrimSpace(arguments) == "null" || d.Decode(value) != nil || d.Decode(new(interface{})) != io.EOF {
		return ErrTask
	}
	return nil
}

func (e Engine) readTool(ctx context.Context, w Work, call ToolCall) (interface{}, error) {
	if len(w.Run.Scope.NotebookIDs)+len(w.Run.Scope.SharedNoteIDs) == 0 {
		return nil, ErrTaskNotFound
	}
	switch call.Function.Name {
	case "list_notebooks":
		var args struct{}
		if err := decodeTool(call.Function.Arguments, &args); err != nil {
			return nil, err
		}
		return e.Tasks.ContextNotebooks(ctx, w)
	case "search_notes":
		args := struct {
			Query  string   `json:"query"`
			Tags   []string `json:"tags"`
			Cursor string   `json:"cursor"`
			Limit  int      `json:"limit"`
		}{Limit: 5}
		if err := decodeTool(call.Function.Arguments, &args); err != nil {
			return nil, err
		}
		return e.Tasks.SearchContext(ctx, w, args.Query, args.Tags, args.Cursor, args.Limit)
	case "read_note":
		var args struct {
			NoteID string `json:"noteId"`
			Offset int    `json:"offset"`
		}
		if err := decodeTool(call.Function.Arguments, &args); err != nil {
			return nil, err
		}
		return e.Tasks.ReadContext(ctx, w, args.NoteID, args.Offset)
	}
	return nil, ErrTask
}
