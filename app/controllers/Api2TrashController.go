package controllers

import (
	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/app/service"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
	"strings"
	"unicode/utf8"
)

func (c Api2) EmptyTrash() revel.Result {
	var p struct {
		Confirmed bool `json:"confirmed"`
	}
	if c.body(&p) != nil || !p.Confirmed {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	service.HistoryMutationMutex.Lock()
	defer service.HistoryMutationMutex.Unlock()
	notes, books, err := db.EmptyTrash(c.GetUserId())
	if err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "saveFailed"})
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "DeletedNotes": notes, "DeletedNotebooks": books})
}

func (c Api2) RestoreTrashNote() revel.Result {
	var p struct {
		NoteID     string `json:"noteId"`
		NotebookID string `json:"notebookId"`
	}
	if c.body(&p) != nil || !bson.IsObjectIdHex(p.NoteID) || p.NotebookID != "" && !bson.IsObjectIdHex(p.NotebookID) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	service.HistoryMutationMutex.Lock()
	defer service.HistoryMutationMutex.Unlock()
	user := c.GetUserId()
	note := noteService.GetNote(p.NoteID, user)
	if note.NoteId == "" || !note.IsTrash || note.IsDeleted {
		return c.RenderJSON(info.Re{Ok: false, Msg: "notExists"})
	}
	if p.NotebookID == "" {
		p.NotebookID = note.NotebookId.Hex()
	}
	book := notebookService.GetNotebook(p.NotebookID, user)
	if book.NotebookId == "" || book.IsTrash || book.IsDeleted {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidNotebook"})
	}
	ok, msg, _ := noteService.UpdateNote(user, p.NoteID, bson.M{"IsTrash": false, "NotebookId": book.NotebookId}, note.Usn)
	return c.RenderJSON(info.Re{Ok: ok, Msg: msg})
}

func (c Api2) RenameTrashTag() revel.Result {
	var p struct {
		OldTag string `json:"oldTag"`
		NewTag string `json:"newTag"`
	}
	if c.body(&p) != nil || strings.TrimSpace(p.OldTag) == "" || strings.TrimSpace(p.NewTag) == "" || utf8.RuneCountInString(p.OldTag) > 200 || utf8.RuneCountInString(p.NewTag) > 200 || strings.ContainsAny(p.NewTag, "\x00\r\n") {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	service.HistoryMutationMutex.Lock()
	defer service.HistoryMutationMutex.Unlock()
	if err := db.RenameTrashTag(c.GetUserId(), p.OldTag, p.NewTag); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "saveFailed"})
	}
	return c.RenderJSON(info.Re{Ok: true})
}
