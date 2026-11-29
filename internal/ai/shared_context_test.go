package ai

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"gopkg.in/mgo.v2/bson"
)

func TestSharedScopeDoesNotGrantWrites(t *testing.T) {
	id := "507f1f77bcf86cd799439011"
	scope, err := (Scope{SharedNoteIDs: []string{id}, IncludeContent: true, AllowTransfers: true}).normalized()
	if err != nil || len(scope.SharedNoteIDs) != 1 || !scope.IncludeContent || scope.AllowTransfers || len(scopedTools(true, scope)) != 5 {
		t.Fatal("shared scope changed write or body permissions", scope, err)
	}
	if _, err = (Scope{SharedNoteIDs: []string{"bad-id"}}).normalized(); err == nil {
		t.Fatal("invalid shared note ID accepted")
	}
	if _, err = (Scope{NotebookIDs: make([]string, 6), SharedNoteIDs: make([]string, 5)}).normalized(); err == nil {
		t.Fatal("combined scope exceeded the selection budget")
	}
}

func TestSharedContextAuthorizationPostgres(t *testing.T) {
	ctx := context.Background()
	f := newTransferFixture(t)
	selection := Scope{SharedNoteIDs: []string{f.foreignNote}}
	if _, err := f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, selection); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal("unshared foreign note was accepted", err)
	}
	// Historical forged grants cannot make somebody else's note accessible.
	grant := bson.NewObjectId().Hex()
	f.exec(t, `INSERT INTO share_notes(id,user_id,note_id,to_user_id) VALUES($1,$2,$3,$2)`, grant, f.owner, f.foreignNote)
	if page, err := f.tasks.AvailableSharedNotes(ctx, f.owner, ""); err != nil || len(page.Items) != 0 {
		t.Fatal("forged grant disclosed selector metadata", page, err)
	}
	f.exec(t, `UPDATE share_notes SET user_id=$2 WHERE id=$1`, grant, f.other)
	if page, err := f.tasks.AvailableSharedNotes(ctx, f.owner, ""); err != nil || len(page.Items) != 1 || page.Items[0].ID != f.foreignNote || page.Items[0].OwnerID != f.other {
		t.Fatal("valid direct grant was not selectable", page, err)
	}
	w := f.work(t, selection)
	n, err := f.tasks.ReadContext(ctx, w, f.foreignNote, 0)
	if err != nil || !n.ReadOnly || n.OwnerID != f.other || n.NotebookID != "" || n.Content != "" {
		t.Fatal("metadata selection exposed a body or notebook", n, err)
	}
	if page, err := f.tasks.SearchContext(ctx, w, "FOREIGN_BODY", nil, "", 5); err != nil || len(page.Notes) != 0 {
		t.Fatal("metadata selection searched a body", page, err)
	}
	if page, err := f.tasks.SearchContext(ctx, w, "Foreign", nil, "", 5); err != nil || len(page.Notes) != 1 || !page.Notes[0].ReadOnly {
		t.Fatal("shared title search failed", page, err)
	}
	if _, err = f.tasks.PlanTransfer(ctx, w, "copy", f.foreignNote, f.target); err == nil {
		t.Fatal("shared read scope granted copying an author's source")
	}
	if err = f.tasks.Finish(ctx, w, "A metadata-only answer", nil, 2, 2, ""); err != nil {
		t.Fatal(err)
	}
	// A second scope explicitly allows the selected shared body.
	selection.IncludeContent = true
	selection.NotebookIDs = []string{f.target}
	selection.AllowTransfers = true
	w = f.work(t, selection)
	if _, err = f.tasks.PlanTransfer(ctx, w, "copy", f.foreignNote, f.target); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal("owned transfer scope could copy a shared source", err)
	}
	n, err = f.tasks.ReadContext(ctx, w, f.foreignNote, 0)
	if err != nil || n.Content != "FOREIGN_BODY" || !n.ReadOnly || n.NotebookID != "" {
		t.Fatal("explicit shared body read failed", n, err)
	}
	// An unselected sibling remains inaccessible even if its notebook is shared.
	sibling := bson.NewObjectId().Hex()
	f.exec(t, `INSERT INTO notes(id,user_id,notebook_id,title,usn) VALUES($1,$2,$3,'Foreign sibling',1)`, sibling, f.other, f.foreign)
	f.exec(t, `INSERT INTO note_contents(id,user_id,content) VALUES($1,$2,'SECRET SIBLING')`, sibling, f.other)
	f.exec(t, `INSERT INTO share_notebooks(id,user_id,notebook_id,to_user_id) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.other, f.foreign, f.owner)
	if _, err = f.tasks.ReadContext(ctx, w, sibling, 0); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal("selected note implicitly authorized a sibling", err)
	}
	proposal := &Proposal{Title: "Based on shared context", Content: w.Run.Snapshot.Content, Tags: w.Run.Snapshot.Tags}
	if err = f.tasks.Finish(ctx, w, "A shared answer", proposal, 2, 2, ""); err != nil {
		t.Fatal(err)
	}
	pending, err := f.tasks.Get(ctx, f.owner, w.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Revocation must hide both snapshots and history derived from that note.
	f.exec(t, `DELETE FROM share_notes WHERE note_id=$1`, f.foreignNote)
	f.exec(t, `DELETE FROM share_notebooks WHERE notebook_id=$1`, f.foreign)
	if _, err = f.tasks.Get(ctx, f.owner, w.Run.ID); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal("revoked sharing exposed a derived task", err)
	}
	if history, err := f.tasks.History(ctx, f.owner, w.Run.SessionID); err != nil || len(history) != 0 {
		t.Fatal("revoked sharing exposed history", history, err)
	}
	if _, err = f.tasks.Approve(ctx, f.owner, w.Run.ID, pending.ProposalDigest, func(_ context.Context, _ *sql.Tx, _ string, _ NoteSnapshot, _ Proposal) (int, error) {
		t.Fatal("revoked context reached a business writer")
		return 0, nil
	}); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal("revoked context could approve a derived edit", err)
	}
	if _, err = f.tasks.Start(ctx, f.owner, w.Run.SessionID, StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Continue", USN: 10}); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal("revoked shared context was reused", err)
	}
}

func TestSharedContextGroupAndNotebookPermissionsPostgres(t *testing.T) {
	for _, mode := range []string{"group-member", "group-owner", "notebook", "parent-only", "disabled-author"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			f := newTransferFixture(t)
			group := bson.NewObjectId().Hex()
			f.exec(t, `INSERT INTO groups(id,user_id,title) VALUES($1,$2,'Readers')`, group, f.other)
			f.exec(t, `INSERT INTO share_notes(id,user_id,note_id,to_group_id) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.other, f.foreignNote, group)
			if mode == "group-member" {
				f.exec(t, `INSERT INTO group_users(id,group_id,user_id) VALUES($1,$2,$3)`, bson.NewObjectId().Hex(), group, f.owner)
			} else if mode == "group-owner" {
				f.exec(t, `UPDATE groups SET user_id=$2 WHERE id=$1`, group, f.owner)
			} else if mode == "notebook" || mode == "disabled-author" {
				f.exec(t, `INSERT INTO share_notebooks(id,user_id,notebook_id,to_user_id) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.other, f.foreign, f.owner)
				if mode == "disabled-author" {
					f.exec(t, `UPDATE users SET flag='D' WHERE id=$1`, f.other)
				}
			} else {
				parent := bson.NewObjectId().Hex()
				f.exec(t, `INSERT INTO notebooks(id,user_id,title) VALUES($1,$2,'Parent')`, parent, f.other)
				f.exec(t, `UPDATE notebooks SET parent_notebook_id=$2 WHERE id=$1`, f.foreign, parent)
				f.exec(t, `INSERT INTO share_notebooks(id,user_id,notebook_id,to_user_id) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.other, parent, f.owner)
			}
			page, err := f.tasks.AvailableSharedNotes(ctx, f.owner, "")
			want := mode != "parent-only" && mode != "disabled-author"
			if err != nil || (len(page.Items) == 1) != want {
				t.Fatal("selector differs from actual read permission", page, err)
			}
		})
	}
}

func TestSharedContextRevocationAndVersionChangesPostgres(t *testing.T) {
	for _, mode := range []string{"trash", "deleted", "disabled-author", "removed-member", "moved-out", "new-version"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			f := newTransferFixture(t)
			group, member := bson.NewObjectId().Hex(), bson.NewObjectId().Hex()
			f.exec(t, `INSERT INTO groups(id,user_id,title) VALUES($1,$2,'Readers')`, group, f.other)
			f.exec(t, `INSERT INTO group_users(id,group_id,user_id) VALUES($1,$2,$3)`, member, group, f.owner)
			f.exec(t, `INSERT INTO share_notebooks(id,user_id,notebook_id,to_group_id) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.other, f.foreign, group)
			w := f.work(t, Scope{SharedNoteIDs: []string{f.foreignNote}, IncludeContent: true})
			if _, err := f.tasks.ReadContext(ctx, w, f.foreignNote, 0); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "trash":
				f.exec(t, `UPDATE notes SET is_trash=true WHERE id=$1`, f.foreignNote)
			case "deleted":
				f.exec(t, `UPDATE notes SET is_deleted=true WHERE id=$1`, f.foreignNote)
			case "disabled-author":
				f.exec(t, `UPDATE users SET flag='D' WHERE id=$1`, f.other)
			case "removed-member":
				f.exec(t, `DELETE FROM group_users WHERE id=$1`, member)
			case "moved-out":
				book := bson.NewObjectId().Hex()
				f.exec(t, `INSERT INTO notebooks(id,user_id,title) VALUES($1,$2,'Not shared')`, book, f.other)
				f.exec(t, `UPDATE notes SET notebook_id=$2 WHERE id=$1`, f.foreignNote, book)
			case "new-version":
				f.exec(t, `UPDATE notes SET usn=usn+1 WHERE id=$1`, f.foreignNote)
			}
			if mode == "new-version" {
				if err := f.tasks.ValidateContext(ctx, w); !errors.Is(err, ErrNoteChanged) {
					t.Fatal("mixed shared versions", err)
				}
				if err := f.tasks.Finish(ctx, w, "Stale answer", nil, 1, 1, ""); err != nil {
					t.Fatal(err)
				}
				r, err := f.tasks.Get(ctx, f.owner, w.Run.ID)
				if err != nil || r.Status != "failed" || r.Error != "aiNoteChanged" || r.Answer != "" {
					t.Fatal("stale derived output published", r, err)
				}
			} else {
				if _, err := f.tasks.Get(ctx, f.owner, w.Run.ID); !errors.Is(err, ErrTaskNotFound) {
					t.Fatal("revoked context still visible", err)
				}
				if _, err := f.tasks.ReadContext(ctx, w, f.foreignNote, 0); !errors.Is(err, ErrTaskNotFound) {
					t.Fatal("revoked body still readable", err)
				}
				if err := f.tasks.Sweep(ctx); err != nil {
					t.Fatal(err)
				}
				var state, answer string
				if err := f.db.QueryRow(`SELECT status,answer FROM ai_runs WHERE id=$1`, w.Run.ID).Scan(&state, &answer); err != nil || state != "failed" || answer != "" {
					t.Fatal("revoked task remained active", state, err)
				}
			}
		})
	}
}

func TestSharedContextSelectorPaginationPostgres(t *testing.T) {
	ctx := context.Background()
	f := newTransferFixture(t)
	f.exec(t, `INSERT INTO notes(id,user_id,notebook_id,title) SELECT lpad(to_hex(x),24,'0'),$1,$2,'Shared page '||x FROM generate_series(1,101) x`, f.other, f.foreign)
	f.exec(t, `INSERT INTO share_notebooks(id,user_id,notebook_id,to_user_id) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.other, f.foreign, f.owner)
	first, err := f.tasks.AvailableSharedNotes(ctx, f.owner, "")
	if err != nil || len(first.Items) != 100 || !first.HasMore || first.NextCursor != first.Items[99].ID {
		t.Fatal("incomplete first selector page", first, err)
	}
	next, err := f.tasks.AvailableSharedNotes(ctx, f.owner, first.NextCursor)
	if err != nil || len(next.Items) != 2 || next.HasMore || next.Items[0].ID <= first.NextCursor {
		t.Fatal("unstable selector cursor", next, err)
	}
}
