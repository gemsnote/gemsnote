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
	controller(owner, map[string]interface{}{"notebookId": book.Hex(), "toUserId": reader.Hex(), "includeChildren": true}).NotebookUnshare()
	if shareService.HasReadPerm(owner.Hex(), reader.Hex(), note.Hex()) {
		t.Fatal("revoked grant still readable")
	}
	if noteService.GetNote(copies[0].NoteId.Hex(), reader.Hex()).NoteId == "" {
		t.Fatal("revoke removed independent copy")
	}
}
