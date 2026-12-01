package controllers

import (
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
)

func (c Api2) NotebookPrivate() revel.Result {
	var p struct {
		NotebookID string `json:"notebookId"`
		Private    *bool  `json:"private"`
		Usn        *int   `json:"usn"`
	}
	if c.body(&p) != nil || !bson.IsObjectIdHex(p.NotebookID) || p.Private == nil || p.Usn == nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	if !notebookService.SetPrivate(c.GetUserId(), p.NotebookID, *p.Private, *p.Usn) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "notebookNotFoundOrConflict"})
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Usn": notebookService.GetNotebook(p.NotebookID, c.GetUserId()).Usn})
}

func (c Api2) NotePrivate() revel.Result {
	var p struct {
		NoteID  string `json:"noteId"`
		Private *bool  `json:"private"`
		Usn     *int   `json:"usn"`
	}
	if c.body(&p) != nil || !bson.IsObjectIdHex(p.NoteID) || p.Private == nil || p.Usn == nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	if !noteService.SetPrivate(c.GetUserId(), p.NoteID, *p.Private, *p.Usn) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "noteNotFoundOrConflict"})
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Usn": noteService.GetNote(p.NoteID, c.GetUserId()).Usn})
}
