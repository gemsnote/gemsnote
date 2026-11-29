package ai

import (
	"context"
	"errors"
	"testing"

	"gopkg.in/mgo.v2/bson"
)

func nextConversationWork(t *testing.T, f transferFixture, previous Work) Work {
	t.Helper()
	ctx := context.Background()
	id, err := f.tasks.Start(ctx, f.owner, previous.Run.SessionID, StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Continue without rereading", USN: 10})
	if err != nil {
		t.Fatal(err)
	}
	w, err := f.tasks.Claim(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestConversationPinsHistoricalSourceVersionsPostgres(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(map[bool]string{false: "owned", true: "shared"}[shared], func(t *testing.T) {
			ctx := context.Background()
			f := newTransferFixture(t)
			scope := Scope{NotebookIDs: []string{f.from}, IncludeContent: true}
			source := f.reference
			if shared {
				source = f.foreignNote
				scope = Scope{SharedNoteIDs: []string{source}, IncludeContent: true}
				f.exec(t, `INSERT INTO share_notes(id,user_id,note_id,to_user_id) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.other, source, f.owner)
			}
			old := f.work(t, scope)
			if _, err := f.tasks.ReadContext(ctx, old, source, 0); err != nil {
				t.Fatal(err)
			}
			if err := f.tasks.Finish(ctx, old, "Answer derived from the previous version", nil, 1, 1, ""); err != nil {
				t.Fatal(err)
			}
			w := nextConversationWork(t, f, old)
			history, err := f.tasks.Conversation(ctx, w, false)
			if err != nil || len(history) != 2 || history[1].Content != "Answer derived from the previous version" {
				t.Fatal("history was not reused", history, err)
			}
			var count int
			if err = f.db.QueryRow(`SELECT count(*) FROM ai_context_references WHERE run_id=$1 AND note_id=$2`, w.Run.ID, source).Scan(&count); err != nil || count != 1 {
				t.Fatal("history dependencies were not pinned", count, err)
			}
			f.exec(t, `UPDATE notes SET usn=usn+1 WHERE id=$1`, source)
			if err = f.tasks.ValidateContext(ctx, w); !errors.Is(err, ErrNoteChanged) {
				t.Fatal("reused history mixed source versions", err)
			}
			if err = f.tasks.Finish(ctx, w, "Stale follow-up", nil, 1, 1, ""); err != nil {
				t.Fatal(err)
			}
			current, err := f.tasks.Get(ctx, f.owner, w.Run.ID)
			if err != nil || current.Status != "failed" || current.Error != "aiNoteChanged" || current.Answer != "" {
				t.Fatal("stale historical context produced an answer", current, err)
			}
			next := nextConversationWork(t, f, w)
			if _, err = f.tasks.Conversation(ctx, next, false); !errors.Is(err, ErrContextChanged) {
				t.Fatal("old source versions reached a new model request", err)
			}
		})
	}
}

func TestConversationInheritedReferenceBudgetRollsBackPostgres(t *testing.T) {
	ctx := context.Background()
	f := newTransferFixture(t)
	f.exec(t, `INSERT INTO share_notes(id,user_id,note_id,to_user_id) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.other, f.foreignNote, f.owner)
	w := f.work(t, Scope{NotebookIDs: []string{f.from}, SharedNoteIDs: []string{f.foreignNote}, IncludeContent: true})
	for _, id := range []string{f.reference, f.foreignNote} {
		if _, err := f.tasks.ReadContext(ctx, w, id, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.tasks.Finish(ctx, w, "Derived from two sources", nil, 1, 1, ""); err != nil {
		t.Fatal(err)
	}
	f.tasks.Limits = DefaultLimits()
	f.tasks.Limits.MaxReadNotes = 1
	next := nextConversationWork(t, f, w)
	if _, err := f.tasks.Conversation(ctx, next, false); !errors.Is(err, ErrTaskLimit) {
		t.Fatal("history bypassed the reference budget", err)
	}
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM ai_context_references WHERE run_id=$1`, next.Run.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed inheritance left partial references", count, err)
	}
}
