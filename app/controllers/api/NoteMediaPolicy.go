package api

import (
	"encoding/json"
	"strings"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/revel/revel"
)

func (c ApiNote) isAPI2() bool {
	return c.Request != nil && strings.HasPrefix(c.Request.URL.Path, "/api2/")
}

func (c ApiNote) notePayload(note info.ApiNote) interface{} {
	if c.isAPI2() {
		return info.API2SyncNote{ApiNote: note, BlockExternalMedia: note.BlockExternalMedia}
	}
	return note
}
func (c ApiNote) notesPayload(notes []info.ApiNote) interface{} {
	if c.isAPI2() {
		return info.NotesForAPI2(notes)
	}
	return notes
}

// A client can retain/enable protection, never clear it. Legacy input remains
// ignored; the public legacy structs deliberately hide this API2-only field.
func (c ApiNote) requestedMediaPolicy() bool {
	if !c.isAPI2() {
		return false
	}
	var p struct{ BlockExternalMedia bool }
	if len(c.Params.JSON) > 0 {
		var payload struct{ BlockExternalMedia json.RawMessage }
		if json.Unmarshal(c.Params.JSON, &payload) != nil {
			return false
		}
		if json.Unmarshal(payload.BlockExternalMedia, &p.BlockExternalMedia) == nil {
			return p.BlockExternalMedia
		}
		var text string
		return json.Unmarshal(payload.BlockExternalMedia, &text) == nil && text == "true"
	}
	c.Params.Bind(&p.BlockExternalMedia, "BlockExternalMedia")
	return p.BlockExternalMedia
}

func (c ApiNote) renderNote(note info.ApiNote) revel.Result { return c.RenderJSON(c.notePayload(note)) }
