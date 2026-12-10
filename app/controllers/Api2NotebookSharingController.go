package controllers

import (
	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/app/service"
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
	for _, item := range books {
		if shareService.HasReadNotebookPerm(c.GetUserId(), p.ToUserID, item.NotebookId.Hex()) {
			return c.RenderJSON(info.Re{Ok: false, Msg: "notebookShareStillGranted"})
		}
	}
	return c.RenderJSON(info.Re{Ok: true})
}

type notebookCopyRequest struct {
	NotebookID      string `json:"notebookId"`
	OwnerID         string `json:"ownerId"`
	ParentID        string `json:"parentNotebookId"`
	IncludeChildren bool   `json:"includeChildren"`
	Mode            string `json:"copyMode"`
	TargetID        string `json:"targetId"`
	USN             int    `json:"usn"`
	CopyID          string `json:"copyId,omitempty"`
	BatchSize       int    `json:"batchSize,omitempty"`
}

func (c Api2) CopySharedNotebook() revel.Result {
	var p notebookCopyRequest
	if c.body(&p) != nil || !bson.IsObjectIdHex(p.NotebookID) || !bson.IsObjectIdHex(p.OwnerID) || p.ParentID != "" && !bson.IsObjectIdHex(p.ParentID) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	me := c.GetUserId()
	if me == p.OwnerID || !shareService.HasReadNotebookPerm(p.OwnerID, me, p.NotebookID) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	if p.Mode != "" && p.Mode != "new" && p.Mode != "update" {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	if p.CopyID != "" || p.BatchSize != 0 {
		return c.copySharedNotebookBatch(p)
	}
	_, inventory, inventoryErr := db.NotebookCopySnapshot(p.OwnerID, p.NotebookID, p.IncludeChildren)
	if inventoryErr != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "saveFailed"})
	}
	if len(inventory) > 100 {
		return c.RenderJSON(info.Re{Ok: false, Msg: "notebookCopyBatchRequired"})
	}
	unlock, err := db.LockSharedCopy(me, p.OwnerID, p.NotebookID, "notebook")
	if err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "saveFailed"})
	}
	defer unlock()
	prior, err := db.SharedCopyTargets(me, p.OwnerID, p.NotebookID, "notebook", "")
	if err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "saveFailed"})
	}
	if p.Mode == "" && len(prior) > 0 {
		return c.RenderJSON(info.Re{Ok: false, Msg: "sharedCopyExists"})
	}
	family := ""
	if p.Mode == "update" {
		found := false
		for _, item := range prior {
			if item.ID == p.TargetID && item.USN == p.USN {
				found = true
			}
		}
		if !found {
			return c.RenderJSON(info.Re{Ok: false, Msg: "conflict"})
		}
		family, err = db.SharedCopyFamily(me, p.TargetID, "notebook")
		if err != nil {
			return c.RenderJSON(info.Re{Ok: false, Msg: "saveFailed"})
		}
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
		created := info.Notebook{}
		if p.Mode == "update" {
			id := ""
			if book.NotebookId.Hex() == p.NotebookID {
				id = p.TargetID
			} else {
				prior, err := db.SharedCopyTargets(me, p.OwnerID, book.NotebookId.Hex(), "notebook", family)
				if err != nil {
					return fail()
				}
				if len(prior) > 0 {
					id = prior[0].ID
				}
			}
			if id != "" {
				created = notebookService.GetNotebook(id, me)
				if created.NotebookId == "" || created.IsDeleted || created.IsTrash {
					return fail()
				}
				if !db.UpdateByQMap(db.Notebooks, bson.M{"_id": created.NotebookId, "UserId": created.UserId, "Usn": created.Usn}, bson.M{"Title": book.Title, "Usn": userService.IncrUsn(me)}) {
					return fail()
				}
			}
		}
		if created.NotebookId == "" {
			created = info.Notebook{NotebookId: bson.NewObjectId(), UserId: bson.ObjectIdHex(me), Title: book.Title, IsPrivate: book.IsPrivate}
			if parent != "" {
				created.ParentNotebookId = bson.ObjectIdHex(parent)
			}
			if family == "" {
				family = created.NotebookId.Hex()
			}
			if db.RecordSharedCopy(me, p.OwnerID, book.NotebookId.Hex(), "notebook", created.NotebookId.Hex(), family) != nil {
				return fail()
			}
			ok, added := notebookService.AddNotebook(created)
			if !ok {
				return fail()
			}
			created = added
		}
		targets[book.NotebookId.Hex()] = created.NotebookId.Hex()
		if root == "" {
			root = created.NotebookId.Hex()
		}
		var notes []info.Note
		db.ListByQ(db.Notes, bson.M{"UserId": bson.ObjectIdHex(p.OwnerID), "NotebookId": book.NotebookId, "IsDeleted": false, "IsTrash": false}, &notes)
		for _, note := range notes {
			mode, target, usn := "new", "", 0
			if p.Mode == "update" {
				prior, err := db.SharedCopyTargets(me, p.OwnerID, note.NoteId.Hex(), "note", family)
				if err != nil {
					return fail()
				}
				if len(prior) > 0 {
					mode, target, usn = "update", prior[0].ID, prior[0].USN
				}
			}
			copy, err := shareService.CopyReceivedNote(me, p.OwnerID, note.NoteId.Hex(), created.NotebookId.Hex(), mode, target, family, usn)
			if err != nil || copy.NoteId == "" {
				return fail()
			}
			copied++
		}
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "NotebookId": root, "CopiedNotes": copied})
}

func (c Api2) RestoreNotebook() revel.Result { return c.notebookTrashAction("restore") }
func (c Api2) PurgeNotebook() revel.Result   { return c.notebookTrashAction("purge") }
func (c Api2) notebookTrashAction(action string) revel.Result {
	var p struct {
		NotebookID string `json:"notebookId"`
	}
	if c.body(&p) != nil || !bson.IsObjectIdHex(p.NotebookID) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	service.HistoryMutationMutex.Lock()
	defer service.HistoryMutationMutex.Unlock()
	if err := db.NotebookTrash(c.GetUserId(), p.NotebookID, action, true); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: err.Error()})
	}
	return c.RenderJSON(info.Re{Ok: true})
}
