package ai

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"gopkg.in/mgo.v2/bson"
)

type transferFixture struct {
	db                                         *sql.DB
	owner, other, note, reference, foreignNote string
	from, target, outside, foreign, attachment string
	profile                                    Profile
	tasks                                      Tasks
}

func newTransferFixture(t *testing.T) transferFixture {
	t.Helper()
	const dsn = "postgres://ai_test:ai_test@127.0.0.1:16432/ai_test?sslmode=disable"
	if os.Getenv("GEMSNOTE_AI_TEST_POSTGRES") != dsn {
		t.Skip("requires isolated AI PostgreSQL on port 16432")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	schema := "ai_test_" + bson.NewObjectId().Hex()
	if _, err = db.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec(`DROP SCHEMA ` + schema + ` CASCADE`) })
	if _, err = db.Exec(`SET search_path TO ` + schema); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../database/schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(raw) + Schema + TaskSchema); err != nil {
		t.Fatal(err)
	}
	f := transferFixture{db: db, owner: bson.NewObjectId().Hex(), other: bson.NewObjectId().Hex(), note: bson.NewObjectId().Hex(), reference: bson.NewObjectId().Hex(), foreignNote: bson.NewObjectId().Hex(), from: bson.NewObjectId().Hex(), target: bson.NewObjectId().Hex(), outside: bson.NewObjectId().Hex(), foreign: bson.NewObjectId().Hex(), attachment: bson.NewObjectId().Hex(), tasks: Tasks{DB: db}}
	f.exec(t, `INSERT INTO users(id,email,username,flag,usn) VALUES($1,'a@example.test','a','A',10),($2,'b@example.test','b','A',10)`, f.owner, f.other)
	f.exec(t, `INSERT INTO notebooks(id,user_id,title,usn) VALUES($1,$5,'Source',2),($2,$5,'Target',3),($3,$5,'Outside',4),($4,$6,'Foreign',5)`, f.from, f.target, f.outside, f.foreign, f.owner, f.other)
	f.exec(t, `INSERT INTO notes(id,user_id,notebook_id,title,usn,is_markdown,tags,created_time) VALUES($1,$4,$6,'Current',10,true,ARRAY['original'],'2020-01-01'),($2,$4,$6,'Reference',9,false,ARRAY['reference'],'2020-01-01'),($3,$5,$7,'Foreign',10,true,'{}','2020-01-01')`, f.note, f.reference, f.foreignNote, f.owner, f.other, f.from, f.foreign)
	f.exec(t, `INSERT INTO note_contents(id,user_id,content) VALUES($1,$4,'SECRET_SOURCE_BODY'),($2,$4,'<p>Rich text</p>'),($3,$5,'FOREIGN_BODY')`, f.note, f.reference, f.foreignNote, f.owner, f.other)
	f.exec(t, `INSERT INTO attachs(id,note_id,upload_user_id,name,title,path,type,size) VALUES($1,$2,$3,'internal-file.pdf','Report','files/private-original.pdf','application/pdf',12)`, f.attachment, f.note, f.owner)
	profiles := Profiles{DB: db, Keys: Keyring{Active: "fixture", Keys: map[string][]byte{"fixture": bytes.Repeat([]byte{3}, 32)}}, Policy: OutboundPolicy{Origins: []string{"https://models.example"}}}
	key := "fixture-key"
	f.profile, err = profiles.Save(context.Background(), f.owner, Profile{Label: "fixture", APIStyle: "openai-chat", Model: "fixture", BaseURL: "https://models.example/v1", ContextLimit: 32768}, &key)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f transferFixture) exec(t *testing.T, query string, args ...interface{}) {
	t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func (f transferFixture) work(t *testing.T, scope Scope) Work {
	t.Helper()
	ctx := context.Background()
	session, err := f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, scope)
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.tasks.Start(ctx, f.owner, session.ID, StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Transfer fixture", USN: 10})
	if err != nil {
		t.Fatal(err)
	}
	w, err := f.tasks.Claim(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func (f transferFixture) scope() Scope {
	return Scope{NotebookIDs: []string{f.from, f.target}, AllowTransfers: true}
}

func (f transferFixture) pending(t *testing.T, operation, source string) Run {
	t.Helper()
	w := f.work(t, f.scope())
	proposal, err := f.tasks.PlanTransfer(context.Background(), w, operation, source, f.target)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.tasks.Finish(context.Background(), w, "Review the operation", &proposal, 10, 5, ""); err != nil {
		t.Fatal(err)
	}
	r, err := f.tasks.Get(context.Background(), f.owner, w.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTransferScopeRemainsExplicit(t *testing.T) {
	scope, err := (Scope{AllowTransfers: true}).normalized()
	if err != nil || scope.AllowTransfers {
		t.Fatal("empty scope granted transfers", err)
	}
	if len(scopedTools(true, Scope{NotebookIDs: []string{"507f1f77bcf86cd799439011"}})) != 5 {
		t.Fatal("read-only scope advertised a mutation tool")
	}
	// Read permissions alone never grant the transfer tool.
	if tools := scopedTools(true, Scope{NotebookIDs: []string{"507f1f77bcf86cd799439011"}, AllowTransfers: true}); len(tools) != 6 || tools[5].Function.Name != "propose_note_transfer" {
		t.Fatal("explicit transfer capability is missing")
	}
}

func TestTransferAuthorizationPostgres(t *testing.T) {
	for _, test := range []string{"default", "read-only", "outside-target", "foreign-target", "outside-source", "foreign-source", "same-target", "bad-operation", "forged-lease"} {
		t.Run(test, func(t *testing.T) {
			f := newTransferFixture(t)
			scope, operation, source, target := f.scope(), "copy", f.note, f.target
			if test == "default" {
				scope = Scope{}
			} else if test == "read-only" {
				scope.AllowTransfers = false
			}
			w := f.work(t, scope)
			switch test {
			case "outside-target":
				target = f.outside
			case "foreign-target":
				target = f.foreign
			case "outside-source":
				f.exec(t, `UPDATE notes SET notebook_id=$2 WHERE id=$1`, f.reference, f.outside)
				source = f.reference
			case "foreign-source":
				source = f.foreignNote
			case "same-target":
				operation, target = "move", f.from
			case "bad-operation":
				operation = "delete"
			case "forged-lease":
				w.Lease = bson.NewObjectId().Hex()
			}
			if _, err := f.tasks.PlanTransfer(context.Background(), w, operation, source, target); err == nil {
				t.Fatal("unauthorized transfer planned")
			}
		})
	}
}

func TestTransferPlanAndIdempotentResultPostgres(t *testing.T) {
	f := newTransferFixture(t)
	r := f.pending(t, "copy", "")
	p := r.Proposal.Transfer
	if p == nil || p.Source.NoteID != f.note || p.Source.ContentDigest != ContentDigest("SECRET_SOURCE_BODY") || p.ResultNoteID == f.note || !validIDs(p.ResultNoteID) || len(p.Attachments) != 1 || p.Attachments[0].ResultID == f.attachment || p.TotalBytes != 12 {
		t.Fatal("incomplete proposal", p)
	}
	raw, err := json.Marshal(p)
	if err != nil || strings.Contains(string(raw), "SECRET_SOURCE_BODY") || strings.Contains(string(raw), "files/private-original.pdf") || strings.Contains(string(raw), "internal-file.pdf") {
		t.Fatal("proposal leaked full body or paths", err)
	}
	var count int
	var notebook, title, content string
	if err = f.db.QueryRow(`SELECT n.notebook_id,n.title,c.content,(SELECT count(*) FROM notes) FROM notes n JOIN note_contents c ON c.id=n.id WHERE n.id=$1`, f.note).Scan(&notebook, &title, &content, &count); err != nil || count != 3 || notebook != f.from || title != "Current" || content != "SECRET_SOURCE_BODY" {
		t.Fatal("planning changed a note", err)
	}
	calls := 0
	writer := func(ctx context.Context, tx *sql.Tx, owner string, before NoteSnapshot, after Proposal) (int, error) {
		calls++
		// This exercises the approval framework, not the eventual file-copy
		// business writer. It must not be described as a complete copy test.
		_, err := tx.ExecContext(ctx, `INSERT INTO notes(id,user_id,notebook_id,title,usn) VALUES($1,$2,$3,'result',20)`, after.Transfer.ResultNoteID, owner, after.Transfer.TargetNotebook.ID)
		return 20, err
	}
	for i := 0; i < 2; i++ {
		result, err := f.tasks.Approve(context.Background(), f.owner, r.ID, r.ProposalDigest, writer)
		if err != nil || result.ResultNoteID != p.ResultNoteID || result.ResultUSN != 20 || result.ProposalStatus != "approved" {
			t.Fatal("result identity was lost", err, result.ResultNoteID)
		}
	}
	if calls != 1 {
		t.Fatal("approval repeated the writer")
	}
}

func TestTransferRechecksResourcesPostgres(t *testing.T) {
	for _, mutation := range []string{"body", "title", "tags", "format", "source-book", "target-title", "target-parent", "attachment-path", "attachment-size", "attachment-add", "attachment-delete", "target-deleted", "permission"} {
		t.Run(mutation, func(t *testing.T) {
			f := newTransferFixture(t)
			r := f.pending(t, "copy", "")
			switch mutation {
			case "body":
				f.exec(t, `UPDATE note_contents SET content='changed without USN' WHERE id=$1`, f.note)
			case "title":
				f.exec(t, `UPDATE notes SET title='changed without USN' WHERE id=$1`, f.note)
			case "tags":
				f.exec(t, `UPDATE notes SET tags=ARRAY['changed'] WHERE id=$1`, f.note)
			case "format":
				f.exec(t, `UPDATE notes SET is_markdown=false WHERE id=$1`, f.note)
			case "source-book":
				f.exec(t, `UPDATE notebooks SET title='Changed source book' WHERE id=$1`, f.from)
			case "target-title":
				f.exec(t, `UPDATE notebooks SET title='Changed target book' WHERE id=$1`, f.target)
			case "target-parent":
				f.exec(t, `UPDATE notebooks SET parent_notebook_id=$2 WHERE id=$1`, f.target, f.outside)
			case "attachment-path":
				f.exec(t, `UPDATE attachs SET path='files/replaced.pdf' WHERE id=$1`, f.attachment)
			case "attachment-size":
				f.exec(t, `UPDATE attachs SET size=13 WHERE id=$1`, f.attachment)
			case "attachment-add":
				f.exec(t, `INSERT INTO attachs(id,note_id,upload_user_id,size) VALUES($1,$2,$3,1)`, bson.NewObjectId().Hex(), f.note, f.owner)
			case "attachment-delete":
				f.exec(t, `DELETE FROM attachs WHERE id=$1`, f.attachment)
			case "target-deleted":
				f.exec(t, `UPDATE notebooks SET is_deleted=true WHERE id=$1`, f.target)
			case "permission":
				f.exec(t, `UPDATE ai_sessions SET scope=jsonb_set(scope,'{allowTransfers}','false') WHERE id=$1`, r.SessionID)
			}
			called := false
			_, err := f.tasks.Approve(context.Background(), f.owner, r.ID, r.ProposalDigest, func(context.Context, *sql.Tx, string, NoteSnapshot, Proposal) (int, error) {
				called = true
				return 99, nil
			})
			if err == nil || called {
				t.Fatal("changed or revoked resource reached writer", err)
			}
			var status string
			if err = f.db.QueryRow(`SELECT status FROM ai_runs WHERE id=$1`, r.ID).Scan(&status); err != nil || status != "awaiting_approval" {
				t.Fatal("failed approval partially committed", status, err)
			}
		})
	}
}

func TestTransferOtherSourceIsPinnedPostgres(t *testing.T) {
	f := newTransferFixture(t)
	w := f.work(t, f.scope())
	p, err := f.tasks.PlanTransfer(context.Background(), w, "move", f.reference, f.target)
	if err != nil || p.Transfer.Source.Markdown || p.Transfer.ResultNoteID != f.reference || p.Transfer.Source.ContentDigest != ContentDigest("<p>Rich text</p>") {
		t.Fatal("rich text transfer changed its format", err)
	}
	var usn int
	if err = f.db.QueryRow(`SELECT usn FROM ai_context_references WHERE run_id=$1 AND note_id=$2`, w.Run.ID, f.reference).Scan(&usn); err != nil || usn != 9 {
		t.Fatal("source version not pinned", err)
	}
	f.exec(t, `UPDATE notes SET usn=11 WHERE id=$1`, f.reference)
	if _, err = f.tasks.PlanTransfer(context.Background(), w, "move", f.reference, f.target); !errors.Is(err, ErrNoteChanged) {
		t.Fatal("replanned a different source version", err)
	}
}

func TestTransferDoesNotTrustWorkSnapshotPostgres(t *testing.T) {
	f := newTransferFixture(t)
	w := f.work(t, f.scope())
	f.exec(t, `UPDATE note_contents SET content='new body' WHERE id=$1`, f.note)
	w.Run.Snapshot.Content = "new body"
	if _, err := f.tasks.PlanTransfer(context.Background(), w, "copy", "", f.target); !errors.Is(err, ErrNoteChanged) {
		t.Fatal("forged Work snapshot bypassed source version", err)
	}
}

func TestTransferPendingSourceExcludesAnotherSessionPostgres(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	first := f.work(t, f.scope())
	// Start an ordinary edit of the other source before the transfer becomes
	// pending, so the unique constraint must arbitrate their eventual proposals.
	session, err := f.tasks.NewSession(ctx, f.owner, f.reference, f.profile.ID, f.profile.Version, Scope{})
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.tasks.Start(ctx, f.owner, session.ID, StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Edit the same source", USN: 9})
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.tasks.Claim(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := f.tasks.PlanTransfer(ctx, first, "move", f.reference, f.target)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.tasks.Finish(ctx, first, "Review transfer", &proposal, 10, 5, ""); err != nil {
		t.Fatal(err)
	}
	if err = f.tasks.Finish(ctx, second, "Review edit", &Proposal{Title: "Changed", Content: second.Run.Snapshot.Content, Tags: second.Run.Snapshot.Tags}, 10, 5, ""); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("two pending proposals target the same source", err)
	}
	if _, err = f.tasks.Start(ctx, f.owner, session.ID, StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Another source edit", USN: 9}); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("new source task ignored transfer proposal", err)
	}
}

func TestFinishRejectsForgedSessionPostgres(t *testing.T) {
	f := newTransferFixture(t)
	w := f.work(t, f.scope())
	session, err := f.tasks.NewSession(context.Background(), f.owner, f.note, f.profile.ID, f.profile.Version, Scope{})
	if err != nil {
		t.Fatal(err)
	}
	w.Run.SessionID = session.ID
	if err = f.tasks.Finish(context.Background(), w, "Forged session", nil, 0, 0, ""); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("different session could finish the run", err)
	}
}

func TestTransferAttachmentBudgetPostgres(t *testing.T) {
	for _, kind := range []string{"negative", "single-size", "total-size", "count"} {
		t.Run(kind, func(t *testing.T) {
			f := newTransferFixture(t)
			w := f.work(t, f.scope())
			switch kind {
			case "negative":
				f.exec(t, `UPDATE attachs SET size=-1 WHERE id=$1`, f.attachment)
			case "single-size":
				f.exec(t, `UPDATE attachs SET size=$2 WHERE id=$1`, f.attachment, MaxTransferAttachmentBytes+1)
			case "total-size":
				f.exec(t, `UPDATE attachs SET size=$2 WHERE id=$1`, f.attachment, MaxTransferAttachmentBytes)
				for i := 0; i < 2; i++ {
					f.exec(t, `INSERT INTO attachs(id,note_id,upload_user_id,size) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.note, f.owner, MaxTransferAttachmentBytes)
				}
			case "count":
				for i := 0; i < MaxTransferAttachments; i++ {
					f.exec(t, `INSERT INTO attachs(id,note_id,upload_user_id,size) VALUES($1,$2,$3,1)`, bson.NewObjectId().Hex(), f.note, f.owner)
				}
			}
			if _, err := f.tasks.PlanTransfer(context.Background(), w, "copy", "", f.target); !errors.Is(err, ErrTaskLimit) {
				t.Fatal("attachment budget ignored", err)
			}
		})
	}
}
