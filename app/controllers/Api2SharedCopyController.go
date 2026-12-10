package controllers

import (
	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
)

func (c Api2) SharedCopyTargets() revel.Result {
	var p struct {
		OwnerID  string `json:"ownerId"`
		SourceID string `json:"sourceId"`
		Kind     string `json:"kind"`
	}
	if c.body(&p) != nil || !bson.IsObjectIdHex(p.OwnerID) || !bson.IsObjectIdHex(p.SourceID) || (p.Kind != "note" && p.Kind != "notebook") {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	user := c.GetUserId()
	allowed := false
	if user != p.OwnerID {
		if p.Kind == "note" {
			allowed = shareService.HasReadPerm(p.OwnerID, user, p.SourceID)
		} else {
			allowed = shareService.HasReadNotebookPerm(p.OwnerID, user, p.SourceID)
		}
	}
	if !allowed {
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	copies, err := db.SharedCopyTargets(user, p.OwnerID, p.SourceID, p.Kind, "")
	if err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "saveFailed"})
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Targets": copies})
}

func (c Api2) CopySharedNotes(noteIds []string, notebookId, fromUserId, copyMode, targetId string, usn int) revel.Result {
	var p struct {
		NoteIDs    []string `json:"noteIds"`
		NotebookID string   `json:"notebookId"`
		OwnerID    string   `json:"fromUserId"`
		Mode       string   `json:"copyMode"`
		TargetID   string   `json:"targetId"`
		USN        int      `json:"usn"`
	}
	p.NoteIDs, p.NotebookID, p.OwnerID, p.Mode, p.TargetID, p.USN = noteIds, notebookId, fromUserId, copyMode, targetId, usn
	if len(c.Params.JSON) > 0 && c.body(&p) != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	if len(p.NoteIDs) == 0 || !bson.IsObjectIdHex(p.OwnerID) || !bson.IsObjectIdHex(p.NotebookID) || (p.Mode == "update" && len(p.NoteIDs) != 1) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	for _, id := range p.NoteIDs {
		if !bson.IsObjectIdHex(id) || !shareService.HasReadPerm(p.OwnerID, c.GetUserId(), id) {
			return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
		}
		if p.Mode == "" {
			copies, err := db.SharedCopyTargets(c.GetUserId(), p.OwnerID, id, "note", "")
			if err != nil {
				return c.RenderJSON(info.Re{Ok: false, Msg: "saveFailed"})
			}
			if len(copies) > 0 {
				return c.RenderJSON(info.Re{Ok: false, Msg: "sharedCopyExists"})
			}
		}
	}
	notes := []info.Note{}
	for _, id := range p.NoteIDs {
		note, err := shareService.CopyReceivedNote(c.GetUserId(), p.OwnerID, id, p.NotebookID, p.Mode, p.TargetID, "", p.USN)
		if err != nil {
			return c.RenderJSON(info.Re{Ok: false, Msg: err.Error()})
		}
		notes = append(notes, note)
	}
	return c.RenderJSON(info.Re{Ok: true, Item: notes})
}
