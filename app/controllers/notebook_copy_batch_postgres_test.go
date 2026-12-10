package controllers

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/app/service"
	"github.com/revel/config"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type copyBatchResult struct {
	Ok                                          bool
	Msg, CopyId, NotebookId                     string
	CopiedNotes, TotalNotes                     int
	Complete                                    bool
	CancelRequested, Cancelled, RestartRequired bool
}

func TestNotebookCopyBatchesPostgres(t *testing.T) {
	dsn := os.Getenv("GEMSNOTE_NOTEBOOK_COPY_TEST_DB")
	if dsn == "" {
		t.Skip("requires disposable notebook copy PostgreSQL fixture")
	}
	if !strings.HasPrefix(dsn, "postgres://") || !strings.Contains(dsn, "@127.0.0.1:") || !strings.Contains(dsn, "/gemsnote_notebook_copy_test?") {
		t.Fatal("use isolated local notebook copy database")
	}
	base, _ := filepath.Abs("../..")
	t.Setenv("GEMSNOTE_DATABASE_DIR", filepath.Join(base, "database"))
	oldConfig, oldBase := revel.Config, revel.BasePath
	revel.Config = config.NewContext()
	revel.BasePath = t.TempDir()
	defer func() { revel.Config = oldConfig; revel.BasePath = oldBase }()
	db.Init(dsn, "")
	defer db.Close()
	service.InitService()
	InitService()
	owner, reader, outsider, book, empty := bson.NewObjectId(), bson.NewObjectId(), bson.NewObjectId(), bson.NewObjectId(), bson.NewObjectId()
	for _, id := range []bson.ObjectId{owner, reader, outsider} {
		if !db.Insert(db.Users, info.User{UserId: id, Username: id.Hex(), Flag: info.FlagAvailable, CreatedTime: time.Now()}) {
			t.Fatal("user fixture")
		}
	}
	for _, b := range []info.Notebook{{NotebookId: book, UserId: owner, Title: "Large source", Usn: 1, CreatedTime: time.Now(), UpdatedTime: time.Now()}, {NotebookId: empty, UserId: owner, ParentNotebookId: book, Title: "Empty child", Usn: 1, CreatedTime: time.Now(), UpdatedTime: time.Now()}} {
		if !db.Insert(db.Notebooks, b) {
			t.Fatal("book fixture")
		}
	}
	for _, id := range []bson.ObjectId{book, empty} {
		if ok, _, _ := shareService.AddShareNotebookToUserId(id.Hex(), 0, owner.Hex(), reader.Hex()); !ok {
			t.Fatal("share fixture")
		}
	}
	const total = 1101
	sources := make([]bson.ObjectId, total)
	for i := range sources {
		sources[i] = bson.NewObjectId()
		if !db.Insert(db.Notes, info.Note{NoteId: sources[i], NotebookId: book, UserId: owner, Title: fmt.Sprintf("Note %04d", i), Usn: 1, IsMarkdown: true, Tags: []string{"batch"}, CreatedTime: time.Now(), UpdatedTime: time.Now()}) {
			t.Fatal("note fixture")
		}
		if i != 800 && !db.Insert(db.NoteContents, info.NoteContent{NoteId: sources[i], UserId: owner, Content: fmt.Sprintf("# body %d", i), CreatedTime: time.Now(), UpdatedTime: time.Now()}) {
			t.Fatal("body fixture")
		}
	}
	call := func(user bson.ObjectId, p notebookCopyRequest) copyBatchResult {
		t.Helper()
		raw, _ := json.Marshal(p)
		rec := httptest.NewRecorder()
		goResponse := &revel.GoResponse{Original: rec, Writer: rec}
		goResponse.Goheader = &revel.GoHeader{Source: goResponse}
		response := revel.NewResponse(goResponse)
		c := Api2{BaseController{&revel.Controller{Params: &revel.Params{JSON: raw}, Response: response, ViewArgs: map[string]interface{}{"Api2UserId": user.Hex()}}}}
		c.CopySharedNotebook().Apply(&revel.Request{}, response)
		var result copyBatchResult
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err, rec.Body.String())
		}
		return result
	}
	p := notebookCopyRequest{NotebookID: book.Hex(), OwnerID: owner.Hex(), IncludeChildren: true}
	if _, _, err := db.NotebookCopySnapshot(owner.Hex(), book.Hex(), true); err != nil {
		t.Fatal("inventory snapshot", err)
	}
	if got := call(reader, p); got.Ok || got.Msg != "notebookCopyBatchRequired" {
		t.Fatal("large unbatched request accepted", got)
	}

	control := func(user bson.ObjectId, id, action string) copyBatchResult {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"copyId": id})
		rec := httptest.NewRecorder()
		goResponse := &revel.GoResponse{Original: rec, Writer: rec}
		goResponse.Goheader = &revel.GoHeader{Source: goResponse}
		response := revel.NewResponse(goResponse)
		c := Api2{BaseController{&revel.Controller{Params: &revel.Params{JSON: raw}, Response: response, ViewArgs: map[string]interface{}{"Api2UserId": user.Hex()}}}}
		if action == "cancel" {
			c.CancelNotebookCopy().Apply(&revel.Request{}, response)
		} else {
			c.ResumeNotebookCopy().Apply(&revel.Request{}, response)
		}
		var result copyBatchResult
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err, rec.Body.String())
		}
		return result
	}
	// A cancellation arriving before the first batch must also prevent late writes.
	early := p
	early.CopyID = bson.NewObjectId().Hex()
	early.BatchSize = 100
	if got := control(reader, early.CopyID, "cancel"); !got.Ok || !got.Cancelled {
		t.Fatal("early cancel", got)
	}
	if got := call(reader, early); !got.Ok || !got.Cancelled || got.CopiedNotes != 0 {
		t.Fatal("late initial batch ignored cancellation", got)
	}
	if got := control(reader, early.CopyID, "resume"); !got.Ok || !got.RestartRequired {
		t.Fatal("early resume", got)
	}
	if got := control(outsider, early.CopyID, "resume"); got.Ok {
		t.Fatal("foreign task resumed", got)
	}
	// Hold the recipient row while an item is publishing. Cancellation must return
	// pending immediately, then acknowledge only after that item has finished.
	cancelReader, cancelBook := bson.NewObjectId(), bson.NewObjectId()
	if !db.Insert(db.Users, info.User{UserId: cancelReader, Username: cancelReader.Hex(), Flag: info.FlagAvailable, CreatedTime: time.Now()}) || !db.Insert(db.Notebooks, info.Notebook{NotebookId: cancelBook, UserId: owner, Title: "Cancel fixture", Usn: 1, CreatedTime: time.Now(), UpdatedTime: time.Now()}) {
		t.Fatal("cancel fixtures")
	}
	for i := 0; i < 3; i++ {
		id := bson.NewObjectId()
		if !db.Insert(db.Notes, info.Note{NoteId: id, NotebookId: cancelBook, UserId: owner, Usn: 1, Title: "Cancel note", CreatedTime: time.Now(), UpdatedTime: time.Now()}) || !db.Insert(db.NoteContents, info.NoteContent{NoteId: id, UserId: owner, Content: "body", CreatedTime: time.Now(), UpdatedTime: time.Now()}) {
			t.Fatal("cancel note fixture")
		}
	}
	if ok, _, _ := shareService.AddShareNotebookToUserId(cancelBook.Hex(), 0, owner.Hex(), cancelReader.Hex()); !ok {
		t.Fatal("cancel share fixture")
	}
	sqlDB, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	held, err := sqlDB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer held.Rollback()
	if _, err = held.Exec(`SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE`, cancelReader.Hex()); err != nil {
		t.Fatal(err)
	}
	cp := notebookCopyRequest{NotebookID: cancelBook.Hex(), OwnerID: owner.Hex(), CopyID: bson.NewObjectId().Hex(), BatchSize: 100}
	running := make(chan copyBatchResult, 1)
	go func() { running <- call(cancelReader, cp) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		job, _ := db.GetNotebookCopyJob(cancelReader.Hex(), cp.CopyID)
		if job != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("batch did not create task")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancelled := make(chan copyBatchResult, 1)
	go func() { cancelled <- control(cancelReader, cp.CopyID, "cancel") }()
	select {
	case got := <-cancelled:
		if !got.Ok || !got.CancelRequested || got.Cancelled {
			t.Fatal("cancellation acknowledged before worker stopped", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancel waited behind active item")
	}
	held.Rollback()
	select {
	case got := <-running:
		if !got.Ok || !got.Cancelled || got.CopiedNotes != 0 {
			t.Fatal("worker did not stop at boundary", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not stop")
	}
	if got := call(cancelReader, cp); !got.Cancelled || got.CopiedNotes != 0 {
		t.Fatal("cancel replay continued", got)
	}
	for i := 0; i < 2; i++ {
		if got := control(cancelReader, cp.CopyID, "resume"); !got.Ok || got.Cancelled {
			t.Fatal("resume not idempotent", got)
		}
	}
	if got := call(cancelReader, cp); !got.Ok || !got.Complete || got.CopiedNotes != 3 {
		t.Fatal("resumed task incomplete", got)
	}
	if got := control(cancelReader, cp.CopyID, "cancel"); !got.Ok || !got.Complete || got.Cancelled {
		t.Fatal("completed task cancelled", got)
	}
	if count := db.Count(db.Notes, bson.M{"UserId": cancelReader}); count != 3 {
		t.Fatal("resume duplicated notes", count)
	}
	p.CopyID = bson.NewObjectId().Hex()
	p.BatchSize = 100
	for batch := 1; batch <= 8; batch++ {
		got := call(reader, p)
		if !got.Ok || got.Complete || got.CopiedNotes != batch*100 || got.TotalNotes != total {
			t.Fatalf("batch %d: %+v", batch, got)
		}
		// Identical requests deliberately carry no cursor. Server checkpoints decide
		// the next batch, including retries after an earlier response was lost.
		if count := db.Count(db.Notes, bson.M{"UserId": reader}); count != batch*100 {
			t.Fatalf("duplicates: %d", count)
		}
		if batch == 1 {
			db.UpdateByQField(db.Notes, bson.M{"_id": sources[100]}, "Usn", 2)
			if changed := call(reader, p); changed.Ok || changed.Msg != "notebookCopySourceChanged" || changed.CopiedNotes != 100 {
				t.Fatal("changed source silently accepted", changed)
			}
			db.UpdateByQField(db.Notes, bson.M{"_id": sources[100]}, "Usn", 1)
		}
		if batch == 4 {
			if got := control(reader, p.CopyID, "cancel"); !got.Ok || !got.Cancelled || got.CopiedNotes != 400 {
				t.Fatal("idle cancel", got)
			}
			if got := call(reader, p); !got.Cancelled || got.CopiedNotes != 400 {
				t.Fatal("cancelled job advanced", got)
			}
			if got := control(reader, p.CopyID, "resume"); !got.Ok {
				t.Fatal("resume", got)
			}
		}
		if batch == 3 {
			db.Close()
			db.Init(dsn, "")
		}
	}
	failed := call(reader, p)
	if failed.Ok || failed.CopiedNotes != 800 || failed.Complete {
		t.Fatal("missing source body silently skipped", failed)
	}
	if count := db.Count(db.Notes, bson.M{"UserId": reader}); count != 800 {
		t.Fatal("failure changed completed copies", count)
	}
	if !db.Insert(db.NoteContents, info.NoteContent{NoteId: sources[800], UserId: owner, Content: "# body 800", CreatedTime: time.Now(), UpdatedTime: time.Now()}) {
		t.Fatal("repair fixture")
	}
	if got := call(outsider, p); got.Ok {
		t.Fatal("another account resumed job")
	}
	for batch := 9; batch <= 11; batch++ {
		got := call(reader, p)
		if !got.Ok || got.CopiedNotes != batch*100 || got.Complete {
			t.Fatal("resume failed", got)
		}
	}
	job, err := db.GetNotebookCopyJob(reader.Hex(), p.CopyID)
	if err != nil {
		t.Fatal(err)
	}
	first := job.Plan[1].Target
	if !db.UpdateByQField(db.Notes, bson.M{"_id": bson.ObjectIdHex(first), "UserId": reader}, "IsTrash", true) {
		t.Fatal("trash fixture")
	}
	if got := call(reader, p); got.Ok || got.Msg != "notebookCopyIncomplete" || got.Complete || got.CopiedNotes != total {
		t.Fatal("incomplete destination passed verification", got)
	}
	db.UpdateByQField(db.Notes, bson.M{"_id": bson.ObjectIdHex(first), "UserId": reader}, "IsTrash", false)
	done := call(reader, p)
	if !done.Ok || !done.Complete || done.CopiedNotes != total {
		t.Fatal("completion", done)
	}
	for retry := 0; retry < 3; retry++ {
		if got := call(reader, p); got != done {
			t.Fatal("completed retry changed receipt", got, done)
		}
	}
	if db.Count(db.Notes, bson.M{"UserId": reader}) != total || db.Count(db.Notebooks, bson.M{"UserId": reader}) != 2 {
		t.Fatal("wrong final counts")
	}
	job, _ = db.GetNotebookCopyJob(reader.Hex(), p.CopyID)
	// Simulate a crash after publishing a new note but before its checkpoint.
	lastNote := 0
	for i, step := range job.Plan {
		if step.Kind == "note" {
			lastNote = i
		}
	}
	lastTarget := job.Plan[lastNote].Target
	lastUSN := noteService.GetNote(lastTarget, reader.Hex()).Usn
	rawDB, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rawDB.Exec(`UPDATE shared_notebook_copy_jobs SET next_index=$2,copied_notes=total_notes-1,complete=false WHERE id=$1`, p.CopyID, lastNote)
	rawDB.Close()
	if err != nil {
		t.Fatal(err)
	}
	db.UpdateByQField(db.Notes, bson.M{"_id": sources[total-1]}, "Usn", 2)
	if got := call(reader, p); got != done {
		t.Fatal("lost checkpoint recovery", got)
	}
	db.UpdateByQField(db.Notes, bson.M{"_id": sources[total-1]}, "Usn", 1)
	if noteService.GetNote(lastTarget, reader.Hex()).Usn != lastUSN || db.Count(db.Notes, bson.M{"UserId": reader}) != total {
		t.Fatal("checkpoint recovery duplicated or overwrote the note")
	}
	for _, step := range job.Plan {
		if step.Kind == "note" {
			source := noteService.GetNote(step.Source, owner.Hex())
			copy := noteService.GetNote(step.Target, reader.Hex())
			body := noteService.GetNoteContent(step.Target, reader.Hex())
			original := noteService.GetNoteContent(step.Source, owner.Hex())
			if source.Title != copy.Title || body.Content != original.Content || !copy.IsMarkdown || len(copy.Tags) != 1 {
				t.Fatal("copy content or metadata missing", step.Source)
			}
		}
	}
	// Updating an existing copy uses the same durable checkpoints and never adds
	// another notebook or another note when a batch response is retried.
	root := notebookService.GetNotebook(done.NotebookId, reader.Hex())
	update := p
	update.CopyID = bson.NewObjectId().Hex()
	update.Mode = "update"
	update.TargetID = root.NotebookId.Hex()
	update.USN = root.Usn
	firstBatch := call(reader, update)
	if !firstBatch.Ok || firstBatch.CopiedNotes != 100 {
		t.Fatal("update first batch", firstBatch)
	}
	firstUSN := noteService.GetNote(first, reader.Hex()).Usn
	if got := call(reader, update); !got.Ok || got.CopiedNotes != 200 {
		t.Fatal("update retry", got)
	}
	if noteService.GetNote(first, reader.Hex()).Usn != firstUSN {
		t.Fatal("retry updated an already committed item twice")
	}
	for {
		got := call(reader, update)
		if !got.Ok {
			t.Fatal("update completion", got)
		}
		if got.Complete {
			break
		}
	}
	if db.Count(db.Notes, bson.M{"UserId": reader}) != total {
		t.Fatal("update created duplicate notes")
	}
}
