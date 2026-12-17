package ai

import (
	"context"
	"testing"

	"gopkg.in/mgo.v2/bson"
)

func TestClientSessionNoteIDPostgres(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	item := ClientSession{ID: bson.NewObjectId().Hex(), Title: "Question", Snapshot: []byte(`{"messages":[{"role":"user","text":"Question"}]}`)}
	for _, id := range []string{f.note, ""} {
		item.NoteID = id
		if err := f.tasks.SaveClientSession(ctx, f.owner, item); err != nil {
			t.Fatal(err)
		}
		items, err := f.tasks.ClientSessions(ctx, f.owner, "")
		if err != nil || len(items) != 1 {
			t.Fatalf("read sessions: %d items, err=%v", len(items), err)
		}
		if items[0].NoteID != id {
			t.Fatalf("got noteId %q, want %q", items[0].NoteID, id)
		}
	}

	generalID := item.ID
	item.ID, item.NoteID = bson.NewObjectId().Hex(), f.note
	if err := f.tasks.SaveClientSession(ctx, f.owner, item); err != nil {
		t.Fatal(err)
	}
	linkedID := item.ID
	for i := 0; i < 30; i++ {
		item.ID, item.NoteID = bson.NewObjectId().Hex(), f.reference
		if err := f.tasks.SaveClientSession(ctx, f.owner, item); err != nil {
			t.Fatal(err)
		}
	}
	for preference, want := range map[string]string{"": item.ID, "unlinked": generalID, f.note: linkedID} {
		items, err := f.tasks.ClientSessions(ctx, f.owner, preference)
		if err != nil || len(items) != 30 || items[0].ID != want {
			t.Fatalf("preference %q: want %s first among 30 results, got %d items, err=%v", preference, want, len(items), err)
		}
	}
}
