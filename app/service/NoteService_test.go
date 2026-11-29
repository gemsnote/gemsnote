package service

import (
	"testing"
	"time"

	"github.com/gemsnote/gemsnote/app/info"
	"gopkg.in/mgo.v2/bson"
)

func TestMultipartAttachmentsDoNotAuthorizeOtherChanges(t *testing.T) {
	before := info.Note{NoteId: bson.NewObjectId(), UserId: bson.NewObjectId(), NotebookId: bson.NewObjectId(), Title: "original", Tags: []string{"keep"}, Usn: 10, UpdatedTime: time.Now()}
	after := before
	after.Usn++
	after.AttachNum++
	after.UpdatedTime = time.Now().Add(time.Second)
	if !SameNoteApartFromAttachments(before, after) {
		t.Fatal("own attachment bookkeeping treated as a note edit")
	}
	for _, change := range []func(*info.Note){
		func(n *info.Note) { n.Title = "other" }, func(n *info.Note) { n.Tags = []string{"other"} }, func(n *info.Note) { n.NotebookId = bson.NewObjectId() }, func(n *info.Note) { n.IsStar = true }, func(n *info.Note) { n.IsTrash = true }, func(n *info.Note) { n.IsDeleted = true }, func(n *info.Note) { n.IsMarkdown = true }, func(n *info.Note) { n.BlockExternalMedia = true },
	} {
		n := after
		change(&n)
		if SameNoteApartFromAttachments(before, n) {
			t.Fatal("concurrent note edit was accepted", n)
		}
	}
}
