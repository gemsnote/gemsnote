package controllers

import (
	"encoding/json"
	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNotebookSharingAndCopyPostgres(t *testing.T) {
	dsn := os.Getenv("GEMSNOTE_NOTEBOOK_SHARING_TEST_DB")
	if dsn == "" {
		t.Skip("requires isolated notebook sharing PostgreSQL fixture")
	}
	if !strings.HasPrefix(dsn, "postgres://") || !strings.Contains(dsn, "@127.0.0.1:") || !strings.Contains(dsn, "/gemsnote_notebook_sharing_test?") {
		t.Fatal("use a disposable local database named gemsnote_notebook_sharing_test")
	}
	databaseDir, err := filepath.Abs("../../database")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEMSNOTE_DATABASE_DIR", databaseDir)
	db.Init(dsn, "")
	defer db.Close()
	owner, reader, outsider := bson.NewObjectId(), bson.NewObjectId(), bson.NewObjectId()
	for id, role := range map[bson.ObjectId]string{owner: "share-owner", reader: "share-reader", outsider: "share-outsider"} {
		name := role + "-" + id.Hex()
		if !db.Insert(db.Users, info.User{UserId: id, Username: name, Email: name + "@example.test", Flag: info.FlagAvailable, CreatedTime: time.Now()}) {
			t.Fatal("insert user")
		}
	}
	book, child, note := bson.NewObjectId(), bson.NewObjectId(), bson.NewObjectId()
	if !db.Insert(db.Notebooks, info.Notebook{NotebookId: book, UserId: owner, Title: "Shared parent", CreatedTime: time.Now(), UpdatedTime: time.Now()}) || !db.Insert(db.Notebooks, info.Notebook{NotebookId: child, ParentNotebookId: book, UserId: owner, Title: "Child", CreatedTime: time.Now(), UpdatedTime: time.Now()}) {
		t.Fatal("insert books")
	}
	if !db.Insert(db.Notes, info.Note{NoteId: note, NotebookId: child, UserId: owner, Title: "Original", IsMarkdown: true, Tags: []string{"share"}, CreatedTime: time.Now(), UpdatedTime: time.Now()}) || !db.Insert(db.NoteContents, info.NoteContent{NoteId: note, UserId: owner, Content: "# original body", CreatedTime: time.Now(), UpdatedTime: time.Now()}) {
		t.Fatal("insert note")
	}
	controller := func(user bson.ObjectId, p interface{}) Api2 {
		raw, _ := json.Marshal(p)
		return Api2{BaseController{Controller: &revel.Controller{Params: &revel.Params{JSON: raw}, ViewArgs: map[string]interface{}{"Api2UserId": user.Hex()}, Response: &revel.Response{}}}}
	}
	controller(owner, map[string]interface{}{"notebookId": book.Hex(), "identity": "SHARE-READER-" + reader.Hex(), "includeChildren": true}).NotebookShare()
	if !shareService.HasReadNotebookPerm(owner.Hex(), reader.Hex(), book.Hex()) || !shareService.HasReadPerm(owner.Hex(), reader.Hex(), note.Hex()) {
		t.Fatal("notebook/descendant grant missing")
	}
	sent, err := shareService.Navigation(owner.Hex())
	if err != nil || len(sent.Recipients) != 1 || len(sent.Recipients[0].NotebookIds) != 2 || len(sent.Recipients[0].DirectNoteIds) != 0 || len(sent.Recipients[0].NoteIds) != 1 {
		t.Fatal("outgoing notebook tree/counts missing", sent, err)
	}
	controller(reader, map[string]interface{}{"notebookId": book.Hex(), "identity": "share-outsider-" + outsider.Hex()}).NotebookShare()
	if shareService.HasReadNotebookPerm(owner.Hex(), outsider.Hex(), book.Hex()) {
		t.Fatal("reader re-shared a foreign notebook")
	}
	controller(reader, map[string]interface{}{"notebookId": book.Hex(), "ownerId": owner.Hex(), "parentNotebookId": book.Hex()}).CopySharedNotebook()
	if db.Count(db.Notebooks, bson.M{"UserId": reader}) != 0 {
		t.Fatal("copy into a foreign parent accepted")
	}
	if shareService.HasUpdatePerm(owner.Hex(), reader.Hex(), note.Hex()) {
		t.Fatal("notebook share is writable")
	}
	for _, user := range []bson.ObjectId{owner, outsider} {
		before := db.Count(db.Notebooks, bson.M{"UserId": user})
		controller(user, map[string]interface{}{"notebookId": book.Hex(), "ownerId": owner.Hex()}).CopySharedNotebook()
		if db.Count(db.Notebooks, bson.M{"UserId": user}) != before {
			t.Fatal("own or unauthorized notebook copied")
		}
	}
	controller(reader, map[string]interface{}{"notebookId": book.Hex(), "ownerId": owner.Hex(), "includeChildren": true}).CopySharedNotebook()
	if db.Count(db.Notebooks, bson.M{"UserId": reader}) != 2 {
		t.Fatal("notebook tree not copied")
	}
	var copies []info.Note
	db.ListByQ(db.Notes, bson.M{"UserId": reader}, &copies)
	if len(copies) != 1 || copies[0].NoteId == note || copies[0].Title != "Original" {
		t.Fatal("independent note copy missing", copies)
	}
	if content := noteService.GetNoteContent(copies[0].NoteId.Hex(), reader.Hex()); content.Content != "# original body" {
		t.Fatal("body not copied", content.Content)
	}
	rootCopies, err := db.SharedCopyTargets(reader.Hex(), owner.Hex(), book.Hex(), "notebook", "")
	if err != nil || len(rootCopies) != 1 {
		t.Fatal("root copy provenance missing", err)
	}
	controller(reader, map[string]interface{}{"notebookId": book.Hex(), "ownerId": owner.Hex(), "includeChildren": true}).CopySharedNotebook()
	if db.Count(db.Notebooks, bson.M{"UserId": reader}) != 2 || db.Count(db.Notes, bson.M{"UserId": reader}) != 1 {
		t.Fatal("repeat notebook copy mutated without confirmation")
	}
	if _, err = shareService.CopyReceivedNote(reader.Hex(), owner.Hex(), note.Hex(), copies[0].NotebookId.Hex(), "", "", "", 0); err == nil || err.Error() != "sharedCopyExists" {
		t.Fatal("repeat note copy accepted without confirmation", err)
	}
	oldBase := revel.BasePath
	revel.BasePath = t.TempDir()
	t.Cleanup(func() { revel.BasePath = oldBase })
	attachmentID := bson.NewObjectId()
	attachmentPath := "files/" + owner.Hex() + "/source.txt"
	if err = os.MkdirAll(filepath.Dir(filepath.Join(revel.BasePath, attachmentPath)), 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(revel.BasePath, attachmentPath), []byte("updated attachment"), 0600); err != nil {
		t.Fatal(err)
	}
	if !db.Insert(db.Attachs, info.Attach{AttachId: attachmentID, NoteId: note, UploadUserId: owner, Title: "source.txt", Name: "source.txt", Path: attachmentPath, Size: 18, CreatedTime: time.Now()}) {
		t.Fatal("source attachment fixture failed")
	}
	newBody := "# revised\n[Attachment](/api2/attachments/download?attachId=" + attachmentID.Hex() + ")"
	if !db.UpdateByQMap(db.Notes, bson.M{"_id": note}, bson.M{"Title": "Source revision", "Tags": []string{"updated"}, "Usn": userService.IncrUsn(owner.Hex())}) || !db.UpdateByQMap(db.NoteContents, bson.M{"_id": note}, bson.M{"Content": newBody}) {
		t.Fatal("update source fixture")
	}
	updated, err := shareService.CopyReceivedNote(reader.Hex(), owner.Hex(), note.Hex(), copies[0].NotebookId.Hex(), "update", copies[0].NoteId.Hex(), "", copies[0].Usn)
	if err != nil || updated.NoteId != copies[0].NoteId || updated.NotebookId != copies[0].NotebookId || updated.Title != "Source revision" {
		t.Fatal("existing note not updated in place", updated, err)
	}
	var copiedAttachments []info.Attach
	db.ListByQ(db.Attachs, bson.M{"NoteId": updated.NoteId}, &copiedAttachments)
	if len(copiedAttachments) != 1 || copiedAttachments[0].AttachId == attachmentID {
		t.Fatal("updated attachment not independent", copiedAttachments)
	}
	updatedBody := noteService.GetNoteContent(updated.NoteId.Hex(), reader.Hex()).Content
	if !strings.Contains(updatedBody, copiedAttachments[0].AttachId.Hex()) || strings.Contains(updatedBody, attachmentID.Hex()) {
		t.Fatal("attachment link not rewritten", updatedBody)
	}
	if len(noteContentHistoryService.ListHistories(updated.NoteId.Hex(), reader.Hex())) == 0 {
		t.Fatal("update lost old-copy history")
	}
	if _, err = shareService.CopyReceivedNote(reader.Hex(), owner.Hex(), note.Hex(), copies[0].NotebookId.Hex(), "update", updated.NoteId.Hex(), "", copies[0].Usn); err == nil || err.Error() != "conflict" {
		t.Fatal("stale update accepted", err)
	}
	newCopy, err := shareService.CopyReceivedNote(reader.Hex(), owner.Hex(), note.Hex(), copies[0].NotebookId.Hex(), "new", "", "", 0)
	if err != nil || newCopy.NoteId == updated.NoteId {
		t.Fatal("explicit new note copy failed", err)
	}
	controller(reader, map[string]interface{}{"notebookId": book.Hex(), "ownerId": owner.Hex(), "includeChildren": true, "copyMode": "update", "targetId": rootCopies[0].ID, "usn": rootCopies[0].USN}).CopySharedNotebook()
	if db.Count(db.Notebooks, bson.M{"UserId": reader}) != 2 || db.Count(db.Notes, bson.M{"UserId": reader}) != 2 {
		t.Fatal("update copied notebook duplicated existing items or removed local items")
	}
	if err := db.SetSharedPlacement(reader.Hex(), note.Hex(), copies[0].NotebookId.Hex()); err != nil {
		t.Fatal(err)
	}
	navigation, err := shareService.Navigation(reader.Hex())
	if err != nil || len(navigation.Placements) != 0 || len(navigation.PlacedShares) != 0 {
		t.Fatal("old placements exposed", err)
	}
	if len(navigation.Owners) != 1 || len(navigation.Owners[0].NoteIds) != 1 {
		t.Fatal("received owner counts missing", navigation.Owners)
	}
	if direct := shareService.ListShareNotes(reader.Hex(), owner.Hex(), 1, 20, "Title", true); direct == nil || len(direct) != 0 {
		t.Fatal("author without direct shares must return empty array", direct)
	}
	if err := shareService.PlaceReceivedNote(reader.Hex(), note.Hex(), copies[0].NotebookId.Hex()); err == nil || err.Error() != "sharedCopyOnly" {
		t.Fatal("moving a received note accepted", err)
	}
	moveController := controller(reader, map[string]string{"noteId": note.Hex(), "notebookId": copies[0].NotebookId.Hex()})
	moveController.MoveSharedNote()
	if moveController.Response.Status != 403 {
		t.Fatal("shared move endpoint must reject")
	}
	if ok, _, _ := shareService.AddShareNoteToUserId(note.Hex(), 0, owner.Hex(), reader.Hex()); !ok {
		t.Fatal("direct share failed")
	}
	direct := shareService.ListShareNotes(reader.Hex(), owner.Hex(), 1, 1, "Title", true)
	if len(direct) != 1 || direct[0].NoteId != note || direct[0].Perm != 0 {
		t.Fatal("author direct-note listing incorrect", direct)
	}
	if len(shareService.ListShareNotes(reader.Hex(), owner.Hex(), 2, 1, "Title", true)) != 0 {
		t.Fatal("direct-note pagination repeated a note")
	}
	if ok, _, _ := shareService.AddShareNotebookToUserId(book.Hex(), 0, owner.Hex(), outsider.Hex()); !ok {
		t.Fatal("second recipient fixture")
	}
	// A recipient cannot revoke an owner's grant, and revoking one recipient
	// must preserve other recipients and independent per-note shares.
	controller(reader, map[string]interface{}{"notebookId": book.Hex(), "toUserId": outsider.Hex(), "includeChildren": true}).NotebookUnshare()
	if !shareService.HasReadNotebookPerm(owner.Hex(), outsider.Hex(), book.Hex()) {
		t.Fatal("foreign notebook revoke accepted")
	}
	controller(owner, map[string]interface{}{"notebookId": book.Hex(), "toUserId": reader.Hex(), "includeChildren": true}).NotebookUnshare()
	if shareService.HasReadNotebookPerm(owner.Hex(), reader.Hex(), book.Hex()) || shareService.HasReadNotebookPerm(owner.Hex(), reader.Hex(), child.Hex()) {
		t.Fatal("notebook grant not revoked")
	}
	if !shareService.HasReadNotebookPerm(owner.Hex(), outsider.Hex(), book.Hex()) {
		t.Fatal("other recipient revoked")
	}
	if !shareService.HasReadPerm(owner.Hex(), reader.Hex(), note.Hex()) {
		t.Fatal("independent note grant revoked")
	}
	if !shareService.DeleteShareNote(note.Hex(), owner.Hex(), reader.Hex()) {
		t.Fatal("direct unshare failed")
	}
	if shareService.HasReadPerm(owner.Hex(), reader.Hex(), note.Hex()) {
		t.Fatal("revoked grant still readable")
	}
	if noteService.GetNote(copies[0].NoteId.Hex(), reader.Hex()).NoteId == "" {
		t.Fatal("revoke removed independent copy")
	}
}
