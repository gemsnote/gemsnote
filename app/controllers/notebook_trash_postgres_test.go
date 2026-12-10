package controllers

import (
	"encoding/json"
	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/app/service"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNotebookTrashHierarchyPostgres(t *testing.T) {
	dsn := os.Getenv("GEMSNOTE_NOTEBOOK_TRASH_TEST_DB")
	if dsn == "" {
		t.Skip("requires isolated notebook trash PostgreSQL")
	}
	if !strings.Contains(dsn, "@127.0.0.1:") || !strings.Contains(dsn, "/gemsnote_notebook_trash_test?") {
		t.Fatal("requires disposable local notebook trash database")
	}
	base, _ := filepath.Abs("../../database")
	t.Setenv("GEMSNOTE_DATABASE_DIR", base)
	db.Init(dsn, "")
	defer db.Close()
	service.InitService()
	u, other, root, child, loose := bson.NewObjectId(), bson.NewObjectId(), bson.NewObjectId(), bson.NewObjectId(), bson.NewObjectId()
	now := time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)
	for _, id := range []bson.ObjectId{u, other} {
		if !db.Insert(db.Users, info.User{UserId: id, Username: id.Hex(), Flag: info.FlagAvailable, CreatedTime: now, Usn: 2}) {
			t.Fatal("user")
		}
	}
	for _, b := range []info.Notebook{{NotebookId: root, UserId: u, Title: "Folder", CreatedTime: now, UpdatedTime: now}, {NotebookId: child, UserId: u, ParentNotebookId: root, Title: "Child", CreatedTime: now, UpdatedTime: now}} {
		if !db.Insert(db.Notebooks, b) {
			t.Fatal("book")
		}
	}
	ids := []bson.ObjectId{bson.NewObjectId(), bson.NewObjectId()}
	for i, id := range ids {
		book := root
		if i == 1 {
			book = child
		}
		if !db.Insert(db.Notes, info.Note{NoteId: id, NotebookId: book, UserId: u, Title: id.Hex(), Usn: i + 1, CreatedTime: now, UpdatedTime: now}) || !db.Insert(db.NoteContents, info.NoteContent{NoteId: id, UserId: u, Content: "preserve body", CreatedTime: now, UpdatedTime: now}) {
			t.Fatal("note")
		}
	}
	looseBook := bson.NewObjectId()
	if !db.Insert(db.Notebooks, info.Notebook{NotebookId: looseBook, UserId: u, Title: "Untouched", CreatedTime: now, UpdatedTime: now}) {
		t.Fatal("loose book")
	}
	if !db.Insert(db.Notes, info.Note{NoteId: loose, NotebookId: looseBook, UserId: u, Title: "Loose trash", IsTrash: true, CreatedTime: now, UpdatedTime: now}) {
		t.Fatal("loose")
	}
	if err := db.NotebookTrash(u.Hex(), root.Hex(), "trash", false); err == nil {
		t.Fatal("nonempty subtree trashed without consent")
	}
	if err := db.NotebookTrash(other.Hex(), root.Hex(), "trash", true); err == nil {
		t.Fatal("foreign trash")
	}
	if err := db.NotebookTrash(u.Hex(), root.Hex(), "purge", true); err == nil {
		t.Fatal("active notebook purged")
	}
	if err := db.NotebookTrash(u.Hex(), root.Hex(), "trash", true); err != nil {
		t.Fatal(err)
	}
	payloads, err := service.NoteS.GetNoteContents(u.Hex(), []string{ids[0].Hex(), ids[1].Hex()})
	if err != nil || len(payloads) != 2 {
		t.Fatal("trash metadata", payloads, err)
	}
	for _, n := range payloads {
		if n.Content != "" || len(n.Files) != 0 {
			t.Fatal("trash sync returned payload", n)
		}
	}
	if service.NoteS.GetNoteContent(ids[0].Hex(), u.Hex()).Content != "preserve body" {
		t.Fatal("server body removed by metadata-only sync")
	}
	if n := service.NotebookS.GetNotebookById(child.Hex()); !n.IsTrash || n.IsDeleted || n.ParentNotebookId != root {
		t.Fatal("hierarchy lost", n)
	}
	if len(service.NotebookS.GetNotebooks(u.Hex())) != 1 {
		t.Fatal("trash appears as active")
	}
	books := service.NotebookS.GetTrashNotebooks(u.Hex())
	if len(books) != 1 || books[0].NotebookId != root || len(books[0].Subs) != 1 || books[0].NumberNotes != 1 {
		t.Fatal("trash tree incomplete", books)
	}
	_, notes := service.NoteS.ListNotes(u.Hex(), "", true, 1, 20, "Title", true, false)
	if len(notes) != 1 || notes[0].NoteId != loose {
		t.Fatal("grouped notes split into loose trash", notes)
	}
	_, notes = service.NoteS.ListNotes(u.Hex(), child.Hex(), true, 1, 20, "Title", true, false)
	if len(notes) != 1 || notes[0].NotebookId != child {
		t.Fatal("folder content missing")
	}
	before := service.NotebookS.GetNotebookById(root.Hex()).Usn
	if err := db.NotebookTrash(u.Hex(), root.Hex(), "trash", true); err != nil {
		t.Fatal("repeat trash", err)
	}
	if service.NotebookS.GetNotebookById(root.Hex()).Usn != before {
		t.Fatal("repeat trash changed USN")
	}
	if err := db.NotebookTrash(u.Hex(), root.Hex(), "restore", true); err != nil {
		t.Fatal(err)
	}
	for i, id := range ids {
		n := service.NoteS.GetNoteById(id.Hex())
		book := root
		if i == 1 {
			book = child
		}
		if n.IsTrash || n.IsDeleted || n.NotebookId != book || !n.CreatedTime.Equal(now) || !n.UpdatedTime.Equal(now) || service.NoteS.GetNoteContent(id.Hex(), u.Hex()).Content != "preserve body" {
			t.Fatal("restoration lost note state", n)
		}
	}
	if n := service.NotebookS.GetNotebookById(child.Hex()); n.IsTrash || n.ParentNotebookId != root {
		t.Fatal("restoration lost hierarchy")
	}
	// Restoring a child while its parent is still in Trash promotes just that subtree.
	if err := db.NotebookTrash(u.Hex(), root.Hex(), "trash", true); err != nil {
		t.Fatal(err)
	}
	if err := db.NotebookTrash(u.Hex(), child.Hex(), "restore", true); err != nil {
		t.Fatal(err)
	}
	if n := service.NotebookS.GetNotebookById(child.Hex()); n.IsTrash || n.ParentNotebookId != "" {
		t.Fatal("restored child still hidden under trash parent", n)
	}
	if err := db.NotebookTrash(u.Hex(), root.Hex(), "purge", true); err != nil {
		t.Fatal(err)
	}
	var purged info.Note
	db.Get(db.Notes, ids[0].Hex(), &purged)
	if !service.NotebookS.GetNotebookById(root.Hex()).IsDeleted || !purged.IsDeleted {
		t.Fatal("purge did not publish tombstones")
	}
	if service.NotebookS.GetNotebookById(child.Hex()).IsDeleted || service.NoteS.GetNoteById(ids[1].Hex()).IsDeleted {
		t.Fatal("purge deleted already-restored child")
	}

	// Restoring metadata must use the server's body, never an empty client cache.
	InitService()
	restoredID := bson.NewObjectId()
	if !db.Insert(db.Notes, info.Note{NoteId: restoredID, NotebookId: looseBook, UserId: u, Title: "Metadata restore", IsTrash: true, CreatedTime: now, UpdatedTime: now}) || !db.Insert(db.NoteContents, info.NoteContent{NoteId: restoredID, UserId: u, Content: "original preserved body", CreatedTime: now, UpdatedTime: now}) {
		t.Fatal("restore fixture")
	}
	raw, _ := json.Marshal(map[string]string{"noteId": restoredID.Hex(), "notebookId": looseBook.Hex()})
	controller := func(user bson.ObjectId) Api2 {
		return Api2{BaseController{&revel.Controller{Params: &revel.Params{JSON: raw}, Response: &revel.Response{}, ViewArgs: map[string]interface{}{"Api2UserId": user.Hex()}}}}
	}
	controller(other).RestoreTrashNote()
	if !service.NoteS.GetNoteById(restoredID.Hex()).IsTrash {
		t.Fatal("foreign user restored note")
	}
	controller(u).RestoreTrashNote()
	if service.NoteS.GetNoteById(restoredID.Hex()).IsTrash || service.NoteS.GetNoteContent(restoredID.Hex(), u.Hex()).Content != "original preserved body" {
		t.Fatal("metadata restore lost original body")
	}
	// Renaming archive tags must also stay server-side and preserve the body.
	db.UpdateByQField(db.Notes, bson.M{"_id": loose}, "Tags", []string{"old", "new"})
	if err := db.RenameTrashTag(u.Hex(), "old", "new"); err != nil {
		t.Fatal(err)
	}
	var archived info.Note
	db.Get(db.Notes, loose.Hex(), &archived)
	if len(archived.Tags) != 1 || archived.Tags[0] != "new" {
		t.Fatal("archive tag rename", archived.Tags)
	}
	// Emptying covers notebook trash and loose notes, preserving active objects
	// and other users. Repetition must not advance the sync cursor.
	emptyBook, foreignBook, foreignNote, live := bson.NewObjectId(), bson.NewObjectId(), bson.NewObjectId(), bson.NewObjectId()
	for _, b := range []info.Notebook{{NotebookId: emptyBook, UserId: u, Title: "Empty trash", IsTrash: true, CreatedTime: now, UpdatedTime: now}, {NotebookId: foreignBook, UserId: other, Title: "Other trash", IsTrash: true, CreatedTime: now, UpdatedTime: now}} {
		if !db.Insert(db.Notebooks, b) {
			t.Fatal("empty fixtures")
		}
	}
	for _, n := range []info.Note{{NoteId: foreignNote, NotebookId: foreignBook, UserId: other, IsTrash: true, CreatedTime: now, UpdatedTime: now}, {NoteId: live, NotebookId: looseBook, UserId: u, Title: "Live", CreatedTime: now, UpdatedTime: now}} {
		if !db.Insert(db.Notes, n) {
			t.Fatal("empty note fixtures")
		}
	}
	if err := db.NotebookTrash(u.Hex(), child.Hex(), "trash", true); err != nil {
		t.Fatal(err)
	}
	removedNotes, removedBooks, err := db.EmptyTrash(u.Hex())
	if err != nil || removedNotes != 2 || removedBooks != 2 {
		t.Fatal("empty result", removedNotes, removedBooks, err)
	}
	if db.Count(db.Notes, bson.M{"UserId": u, "IsTrash": true, "IsDeleted": false}) != 0 || db.Count(db.Notebooks, bson.M{"UserId": u, "IsTrash": true, "IsDeleted": false}) != 0 {
		t.Fatal("trash not empty")
	}
	if service.NoteS.GetNoteById(live.Hex()).NoteId != live || service.NotebookS.GetNotebookById(looseBook.Hex()).IsDeleted {
		t.Fatal("active data removed")
	}
	if n := service.NoteS.GetNoteById(foreignNote.Hex()); n.NoteId != foreignNote || n.IsDeleted || !n.IsTrash {
		t.Fatal("another user's trash removed")
	}
	if service.NotebookS.GetNotebookById(foreignBook.Hex()).IsDeleted {
		t.Fatal("another user's notebook removed")
	}
	beforeNoteUSN := service.NotebookS.GetNotebookById(child.Hex()).Usn
	if n, b, err := db.EmptyTrash(u.Hex()); err != nil || n != 0 || b != 0 {
		t.Fatal("empty is not idempotent", n, b, err)
	}
	if service.NotebookS.GetNotebookById(child.Hex()).Usn != beforeNoteUSN {
		t.Fatal("empty retry changed tombstone")
	}

}
