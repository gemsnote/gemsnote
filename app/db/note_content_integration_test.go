package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/internal/ai"
	"gopkg.in/mgo.v2/bson"
)

func ordinaryContentHistory(f aiCopyFixture) info.EachHistory {
	return info.EachHistory{Content: f.body, IsMarkdown: true, FilesComplete: true,
		Files:             []info.NoteFile{{FileId: f.image}, {FileId: f.attachment, IsAttach: true}},
		AttachmentRecords: []info.Attach{{AttachId: bson.ObjectIdHex(f.attachment), NoteId: bson.ObjectIdHex(f.source), UploadUserId: bson.ObjectIdHex(f.owner), Path: f.original}}}
}

func editRun(t *testing.T, f aiCopyFixture) ai.Run {
	t.Helper()
	ctx := context.Background()
	if _, err := f.tasks.Cancel(ctx, f.owner, f.run.ID, true); err != nil {
		t.Fatal(err)
	}
	id, err := f.tasks.Start(ctx, f.owner, f.run.SessionID, ai.StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Edit body", USN: 10, IncludeContent: true})
	if err != nil {
		t.Fatal(err)
	}
	w, err := f.tasks.Claim(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	proposal := ai.Proposal{Title: w.Run.Snapshot.Title, Content: "AI body", Tags: w.Run.Snapshot.Tags}
	if err = f.tasks.Finish(ctx, w, "Review edit", &proposal, 10, 5, ""); err != nil {
		t.Fatal(err)
	}
	run, err := f.tasks.Get(ctx, f.owner, id)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func secondContentWriter(t *testing.T, f aiCopyFixture) *PostgresDatabase {
	t.Helper()
	var schema string
	if err := f.db.QueryRow(`SELECT current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	conn, err := sql.Open("postgres", "postgres://ai_test:ai_test@127.0.0.1:16432/ai_test?sslmode=disable&search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(4)
	t.Cleanup(func() { conn.Close() })
	return &PostgresDatabase{db: conn}
}

func TestOrdinaryContentAndAIApprovalCompeteAcrossConnections(t *testing.T) {
	for _, order := range []string{"ordinary-first", "ai-first", "concurrent"} {
		t.Run(order, func(t *testing.T) {
			f := newAICopyFixture(t)
			run := editRun(t, f)
			writer := secondContentWriter(t, f)
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			history := ordinaryContentHistory(f)
			approve := func() error {
				_, err := f.tasks.Approve(ctx, f.owner, run.ID, run.ProposalDigest, func(ctx context.Context, tx *sql.Tx, owner string, before ai.NoteSnapshot, after ai.Proposal) (int, error) {
					return WriteAINote(ctx, tx, owner, before, after, history)
				})
				return err
			}
			ordinary := func() error {
				_, err := writer.saveNoteContentCAS(ctx, f.owner, f.source, 10, "Ordinary body", "", time.Now().UTC(), history)
				return err
			}
			var ordinaryErr, aiErr error
			switch order {
			case "ordinary-first":
				ordinaryErr, aiErr = ordinary(), approve()
			case "ai-first":
				aiErr, ordinaryErr = approve(), ordinary()
			default:
				var group sync.WaitGroup
				start := make(chan struct{})
				group.Add(2)
				go func() { defer group.Done(); <-start; ordinaryErr = ordinary() }()
				go func() { defer group.Done(); <-start; aiErr = approve() }()
				close(start)
				group.Wait()
			}
			if (ordinaryErr == nil) == (aiErr == nil) {
				t.Fatal("expected exactly one committed writer", ordinaryErr, aiErr)
			}
			if ordinaryErr != nil && !errors.Is(ordinaryErr, ErrNoteContentConflict) || aiErr != nil && !errors.Is(aiErr, ai.ErrNoteChanged) {
				t.Fatal("unexpected contention failure", ordinaryErr, aiErr)
			}
			var body string
			var usn int
			if err := f.db.QueryRow(`SELECT n.usn,c.content FROM notes n JOIN note_contents c ON c.id=n.id WHERE n.id=$1`, f.source).Scan(&usn, &body); err != nil {
				t.Fatal(err)
			}
			want := "AI body"
			if ordinaryErr == nil {
				want = "Ordinary body"
			}
			if body != want || usn <= 10 {
				t.Fatal("body/USN overwritten", body, usn, want)
			}
		})
	}
}

func TestOrdinaryContentRollbackAndFinalVersion(t *testing.T) {
	f := newAICopyFixture(t)
	p := secondContentWriter(t, f)
	history := ordinaryContentHistory(f)
	f.exec(t, `CREATE FUNCTION reject_body() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected body failure'; END $$; CREATE TRIGGER reject_body BEFORE UPDATE ON note_contents FOR EACH ROW EXECUTE FUNCTION reject_body()`)
	ctx := context.Background()
	if _, err := p.saveNoteContentCAS(ctx, f.owner, f.source, 10, "new body", "", time.Now().UTC(), history); err == nil {
		t.Fatal("injected failure committed")
	}
	var count, noteUSN, userUSN int
	var body, state string
	if err := f.db.QueryRow(`SELECT n.usn,u.usn,c.content,(SELECT count(*) FROM note_content_histories WHERE id=n.id),(SELECT upload_state FROM files WHERE id=$2) FROM notes n JOIN users u ON u.id=n.user_id JOIN note_contents c ON c.id=n.id WHERE n.id=$1`, f.source, f.image).Scan(&noteUSN, &userUSN, &body, &count, &state); err != nil {
		t.Fatal(err)
	}
	if noteUSN != 10 || userUSN != 10 || body != f.body || count != 0 || state != "pending" {
		t.Fatal("partial save survived rollback", noteUSN, userUSN, body, count, state)
	}
	f.exec(t, `DROP TRIGGER reject_body ON note_contents`)
	now := time.Now().UTC().Truncate(time.Microsecond)
	next, err := p.saveNoteContentCAS(ctx, f.owner, f.source, 10, "new body", "new abstract", now, history)
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	var nTime, cTime time.Time
	var policy bool
	if err = f.db.QueryRow(`SELECT n.usn,c.content,n.updated_time,c.updated_time,n.block_external_media,h.histories FROM notes n JOIN note_contents c ON c.id=n.id JOIN note_content_histories h ON h.id=n.id WHERE n.id=$1`, f.source).Scan(&noteUSN, &body, &nTime, &cTime, &policy, &raw); err != nil {
		t.Fatal(err)
	}
	var versions []info.EachHistory
	if err = json.Unmarshal(raw, &versions); err != nil {
		t.Fatal(err)
	}
	if noteUSN != next || next <= 10 || body != "new body" || !nTime.Equal(now) || !cTime.Equal(now) || !policy || len(versions) != 1 || versions[0].Content != body {
		t.Fatal("inconsistent final version", next, noteUSN, body, nTime, cTime, policy, versions)
	}
	if _, err = p.saveNoteContentCAS(ctx, f.owner, f.source, 10, "stale body", "", now, history); !errors.Is(err, ErrNoteContentConflict) {
		t.Fatal("stale metadata USN overwrote body", err)
	}
}

func TestOrdinaryImportedZeroUSNAndDisabledAccount(t *testing.T) {
	f := newAICopyFixture(t)
	p := secondContentWriter(t, f)
	f.exec(t, `UPDATE notes SET usn=0 WHERE id=$1`, f.source)
	ctx := context.Background()
	history := ordinaryContentHistory(f)
	if next, err := p.saveNoteContentCAS(ctx, f.owner, f.source, 0, "Imported note edited", "", time.Now().UTC(), history); err != nil || next <= 0 {
		t.Fatal("zero-USN imported note could not be edited", next, err)
	}
	var version int
	if err := f.db.QueryRow(`SELECT usn FROM notes WHERE id=$1`, f.source).Scan(&version); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE users SET flag='D' WHERE id=$1`, f.owner)
	history.Content = "Imported note edited"
	if _, err := p.saveNoteContentCAS(ctx, f.owner, f.source, version, "Must not write", "", time.Now().UTC(), history); !errors.Is(err, ErrNoteContentConflict) {
		t.Fatal("disabled owner saved a body", err)
	}
	var body string
	if err := f.db.QueryRow(`SELECT content FROM note_contents WHERE id=$1`, f.source).Scan(&body); err != nil || body != history.Content {
		t.Fatal("disabled save changed content", body, err)
	}
}
