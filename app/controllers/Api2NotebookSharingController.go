package controllers

import (
	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
	"strings"
)

// Notebook sharing uses live read-only notebook grants, not per-note copies.
func (c Api2) NotebookShare() revel.Result {
	var p struct {
		NotebookID      string `json:"notebookId"`
		Identity        string `json:"identity"`
		IncludeChildren bool   `json:"includeChildren"`
	}
	if c.body(&p) != nil || !bson.IsObjectIdHex(p.NotebookID) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	owner := c.GetUserId()
	book := notebookService.GetNotebook(p.NotebookID, owner)
	if book.NotebookId == "" || book.IsDeleted || book.IsTrash {
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	target := userService.GetUserInfoByName(strings.TrimSpace(p.Identity))
	if !target.UserId.Valid() || target.Flag == info.FlagDisabled {
		return c.RenderJSON(info.Re{Ok: false, Msg: "无该用户"})
	}
	if target.UserId.Hex() == owner {
		return c.RenderJSON(info.Re{Ok: false, Msg: "不能分享给自己"})
	}
	books := []info.Notebook{book}
	if p.IncludeChildren {
		books = append(books, notebookSharingDescendants(owner, p.NotebookID)...)
	}
	for _, item := range books {
		if ok, msg, _ := shareService.AddShareNotebookToUserId(item.NotebookId.Hex(), 0, owner, target.UserId.Hex()); !ok {
			return c.RenderJSON(info.Re{Ok: false, Msg: msg})
		}
	}
	return c.RenderJSON(info.Re{Ok: true})
}

func notebookSharingDescendants(owner, parent string) []info.Notebook {
	var all []info.Notebook
	db.ListByQ(db.Notebooks, bson.M{"UserId": bson.ObjectIdHex(owner), "IsDeleted": false, "IsTrash": false}, &all)
	result := []info.Notebook{}
	seen := map[string]bool{parent: true}
	queue := []string{parent}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, book := range all {
			id := book.NotebookId.Hex()
			if book.ParentNotebookId.Hex() == current && !seen[id] {
				seen[id] = true
				result = append(result, book)
				queue = append(queue, id)
			}
		}
	}
	return result
}

func (c Api2) NotebookShareMembers() revel.Result {
	var p struct {
		NotebookID string `json:"notebookId"`
	}
	if c.body(&p) != nil || !bson.IsObjectIdHex(p.NotebookID) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	book := notebookService.GetNotebook(p.NotebookID, c.GetUserId())
	if book.NotebookId == "" || book.IsDeleted || book.IsTrash {
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	var shares []info.ShareNotebook
	db.ListByQ(db.ShareNotebooks, bson.M{"NotebookId": book.NotebookId, "UserId": book.UserId}, &shares)
	users := []map[string]string{}
	for _, share := range shares {
		if !share.ToUserId.Valid() {
			continue
		}
		u := userService.GetUserInfo(share.ToUserId.Hex())
		if u.UserId.Valid() {
			users = append(users, map[string]string{"UserId": u.UserId.Hex(), "Username": u.Username})
		}
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Users": users})
}

func (c Api2) NotebookUnshare() revel.Result {
	var p struct {
		NotebookID      string `json:"notebookId"`
		ToUserID        string `json:"toUserId"`
		IncludeChildren bool   `json:"includeChildren"`
	}
	if c.body(&p) != nil || !bson.IsObjectIdHex(p.NotebookID) || !bson.IsObjectIdHex(p.ToUserID) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	book := notebookService.GetNotebook(p.NotebookID, c.GetUserId())
	if book.NotebookId == "" || book.IsDeleted || book.IsTrash {
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	books := []info.Notebook{book}
	if p.IncludeChildren {
		books = append(books, notebookSharingDescendants(c.GetUserId(), p.NotebookID)...)
	}
	for _, item := range books {
		if !shareService.DeleteShareNotebook(item.NotebookId.Hex(), c.GetUserId(), p.ToUserID) {
			return c.RenderJSON(info.Re{Ok: false, Msg: "sharingLoadFailed"})
		}
	}
	return c.RenderJSON(info.Re{Ok: true})
}

func (c Api2) CopySharedNotebook() revel.Result {
	var p struct {
		NotebookID      string `json:"notebookId"`
		OwnerID         string `json:"ownerId"`
		ParentID        string `json:"parentNotebookId"`
		IncludeChildren bool   `json:"includeChildren"`
	}
	if c.body(&p) != nil || !bson.IsObjectIdHex(p.NotebookID) || !bson.IsObjectIdHex(p.OwnerID) || p.ParentID != "" && !bson.IsObjectIdHex(p.ParentID) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	me := c.GetUserId()
	if me == p.OwnerID || !shareService.HasReadNotebookPerm(p.OwnerID, me, p.NotebookID) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	if p.ParentID != "" {
		b := notebookService.GetNotebook(p.ParentID, me)
		if b.NotebookId == "" || b.IsDeleted || b.IsTrash {
			return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
		}
	}
	source := notebookService.GetNotebook(p.NotebookID, p.OwnerID)
	books := []info.Notebook{source}
	if p.IncludeChildren {
		for _, book := range notebookSharingDescendants(p.OwnerID, p.NotebookID) {
			if shareService.HasReadNotebookPerm(p.OwnerID, me, book.NotebookId.Hex()) {
				books = append(books, book)
			}
		}
	}
	targets := map[string]string{}
	copied := 0
	root := ""
	fail := func() revel.Result {
		return c.RenderJSON(map[string]interface{}{"Ok": false, "Msg": "notebookCopyPartial", "NotebookId": root, "CopiedNotes": copied})
	}
	for _, book := range books {
		if !shareService.HasReadNotebookPerm(p.OwnerID, me, book.NotebookId.Hex()) {
			return fail()
		}
		parent := p.ParentID
		if book.NotebookId.Hex() != p.NotebookID {
			if mapped := targets[book.ParentNotebookId.Hex()]; mapped != "" {
				parent = mapped
			}
		}
		created := info.Notebook{NotebookId: bson.NewObjectId(), UserId: bson.ObjectIdHex(me), Title: book.Title, IsPrivate: book.IsPrivate}
		if parent != "" {
			created.ParentNotebookId = bson.ObjectIdHex(parent)
		}
		ok, created := notebookService.AddNotebook(created)
		if !ok {
			return fail()
		}
		targets[book.NotebookId.Hex()] = created.NotebookId.Hex()
		if root == "" {
			root = created.NotebookId.Hex()
		}
		var notes []info.Note
		db.ListByQ(db.Notes, bson.M{"UserId": bson.ObjectIdHex(p.OwnerID), "NotebookId": book.NotebookId, "IsDeleted": false, "IsTrash": false}, &notes)
		for _, note := range notes {
			copy := noteService.CopySharedNote(note.NoteId.Hex(), created.NotebookId.Hex(), p.OwnerID, me)
			if copy.NoteId == "" {
				return fail()
			}
			copied++
		}
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "NotebookId": root, "CopiedNotes": copied})
}
