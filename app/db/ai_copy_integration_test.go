package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/gemsnote/gemsnote/internal/notefiles"
	"gopkg.in/mgo.v2/bson"
)

type aiCopyFixture struct {
	db                                       *sql.DB
	owner, source, target, attachment, image string
	root, original, body                     string
	bytes                                    []byte
	tasks                                    ai.Tasks
	run                                      ai.Run
}

func newAICopyFixture(t *testing.T, richText ...bool) aiCopyFixture {
	t.Helper()
	const dsn = "postgres://ai_test:ai_test@127.0.0.1:16432/ai_test?sslmode=disable"
	if os.Getenv("GEMSNOTE_AI_TEST_POSTGRES") != dsn {
		t.Skip("requires disposable AI PostgreSQL on port 16432")
	}
	control, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { control.Close() })
	schema := "ai_test_" + bson.NewObjectId().Hex()
	if _, err = control.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { control.Exec(`DROP SCHEMA ` + schema + ` CASCADE`) })
	// Every connection gets the isolated schema, so concurrent approvals
	// really contend through separate PostgreSQL transactions/connections.
	database, err := sql.Open("postgres", dsn+"&search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(6)
	t.Cleanup(func() { database.Close() })
	raw, err := os.ReadFile("../../database/schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(string(raw) + ai.Schema + ai.TaskSchema); err != nil {
		t.Fatal(err)
	}
	f := aiCopyFixture{db: database, owner: bson.NewObjectId().Hex(), source: bson.NewObjectId().Hex(), target: bson.NewObjectId().Hex(), attachment: bson.NewObjectId().Hex(), image: bson.NewObjectId().Hex(), root: t.TempDir(), original: "files/original.dat", bytes: []byte("original independent attachment")}
	f.tasks = ai.Tasks{DB: database}
	f.body = "# Source\n[Report](/api2/attachments/download?attachId=" + f.attachment + ")\n[Absolute](https://notes.example/api2/attachments/download?attachId=" + f.attachment + ")\n[Foreign](https://foreign.example/api2/attachments/download?attachId=" + f.attachment + ")\nPlain ID: " + f.attachment + "\n![image](/api2/file/getImage?fileId=" + f.image + ")"
	markdown := len(richText) == 0 || !richText[0]
	if !markdown {
		f.body = `<p>Original rich text</p><a href="/api2/attachments/download?attachId=` + f.attachment + `">Report</a><img src="/api2/file/getImage?fileId=` + f.image + `">`
	}
	from := bson.NewObjectId().Hex()
	f.exec(t, `INSERT INTO users(id,email,username,flag,usn) VALUES($1,'copy@example.test','copy','A',10)`, f.owner)
	f.exec(t, `INSERT INTO notebooks(id,user_id,title,usn,number_notes) VALUES($1,$3,'Source',1,1),($2,$3,'Target',2,99)`, from, f.target, f.owner)
	f.exec(t, `INSERT INTO notes(id,user_id,notebook_id,title,tags,is_markdown,is_star,is_blog,is_top,is_recommend,url_title,usn,attach_num,created_time,updated_time) VALUES($1,$2,$3,'Original title',ARRAY['keep'],$4,true,true,true,true,'published',10,1,'2019-01-01','2020-01-01')`, f.source, f.owner, from, markdown)
	f.exec(t, `INSERT INTO note_contents(id,user_id,content) VALUES($1,$2,$3)`, f.source, f.owner, f.body)
	f.exec(t, `UPDATE notes SET block_external_media=true WHERE id=$1`, f.source)
	f.exec(t, `INSERT INTO attachs(id,note_id,upload_user_id,name,title,type,path,size) VALUES($1,$2,$3,'internal.dat','Report.dat','application/octet-stream',$4,$5)`, f.attachment, f.source, f.owner, f.original, len(f.bytes))
	f.exec(t, `INSERT INTO files(id,user_id,upload_state) VALUES($1,$2,'pending')`, f.image, f.owner)
	f.exec(t, `INSERT INTO note_tags(id,user_id,tag,usn,count) VALUES($1,$2,'keep',9,1)`, bson.NewObjectId().Hex(), f.owner)
	if err = os.MkdirAll(filepath.Dir(filepath.Join(f.root, f.original)), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.root, f.original), f.bytes, 0600); err != nil {
		t.Fatal(err)
	}
	profiles := ai.Profiles{DB: database, Keys: ai.Keyring{Active: "fixture", Keys: map[string][]byte{"fixture": bytes.Repeat([]byte{4}, 32)}}, Policy: ai.OutboundPolicy{Origins: []string{"https://models.example"}}}
	key := "fixture-key"
	p, err := profiles.Save(context.Background(), f.owner, ai.Profile{Label: "fixture", APIStyle: "openai-chat", Model: "fixture", BaseURL: "https://models.example/v1", ContextLimit: 32768}, &key)
	if err != nil {
		t.Fatal(err)
	}
	session, err := f.tasks.NewSession(context.Background(), f.owner, f.source, p.ID, p.Version, ai.Scope{NotebookIDs: []string{from, f.target}, AllowTransfers: true})
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.tasks.Start(context.Background(), f.owner, session.ID, ai.StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Copy source", USN: 10})
	if err != nil {
		t.Fatal(err)
	}
	w, err := f.tasks.Claim(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := f.tasks.PlanTransfer(context.Background(), w, "copy", "", f.target)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.tasks.Finish(context.Background(), w, "Review copy", &proposal, 10, 5, ""); err != nil {
		t.Fatal(err)
	}
	f.run, err = f.tasks.Get(context.Background(), f.owner, id)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f aiCopyFixture) exec(t *testing.T, query string, args ...interface{}) {
	t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func (f aiCopyFixture) reserve(t *testing.T) {
	t.Helper()
	if err := f.tasks.ReserveCopyFiles(context.Background(), f.owner, f.run.ID, f.run.ProposalDigest); err != nil {
		t.Fatal(err)
	}
}

func (f aiCopyFixture) write(ctx context.Context, tx *sql.Tx, owner string, _ ai.NoteSnapshot, after ai.Proposal) (int, error) {
	return WriteAICopy(ctx, tx, owner, f.run.ID, *after.Transfer, f.root, ai.MaxTransferAttachmentBytes, "https://notes.example")
}

func (f aiCopyFixture) assertUncommitted(t *testing.T) {
	t.Helper()
	var count, tags, receipts int
	var state, title string
	var sourceUSN int
	if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM notes WHERE id=$1)+(SELECT count(*) FROM attachs WHERE id=$2)+(SELECT count(*) FROM note_images WHERE note_id=$1),
 (SELECT count FROM note_tags WHERE user_id=$3 AND tag='keep'),(SELECT count(*) FROM ai_file_copies WHERE run_id=$4),
 (SELECT upload_state FROM files WHERE id=$5),(SELECT title FROM notes WHERE id=$6),(SELECT usn FROM notes WHERE id=$6)`, f.run.Proposal.Transfer.ResultNoteID, f.run.Proposal.Transfer.Attachments[0].ResultID, f.owner, f.run.ID, f.image, f.source).Scan(&count, &tags, &receipts, &state, &title, &sourceUSN); err != nil || count != 0 || tags != 1 || receipts != 1 || state != "pending" || title != "Original title" || sourceUSN != 10 {
		t.Fatal("partial copy state survived rollback", count, tags, receipts, state, err)
	}
}

func TestAICopyFilesTransactionalAndIndependent(t *testing.T) {
	f := newAICopyFixture(t)
	ctx := context.Background()
	if _, err := f.tasks.Approve(ctx, f.owner, f.run.ID, f.run.ProposalDigest, f.write); !errors.Is(err, ai.ErrTaskConflict) {
		t.Fatal("copied files without recovery receipt", err)
	}
	f.reserve(t)
	f.reserve(t)
	rollback := errors.New("injected after copy mutations")
	if _, err := f.tasks.Approve(ctx, f.owner, f.run.ID, f.run.ProposalDigest, func(ctx context.Context, tx *sql.Tx, owner string, before ai.NoteSnapshot, after ai.Proposal) (int, error) {
		if _, err := f.write(ctx, tx, owner, before, after); err != nil {
			return 0, err
		}
		return 0, rollback
	}); !errors.Is(err, rollback) {
		t.Fatal("copy rollback injection", err)
	}
	f.assertUncommitted(t)
	stored, _ := notefiles.CopyPath(f.owner, f.run.Proposal.Transfer.Attachments[0].ResultID)
	prepared, err := os.Stat(filepath.Join(f.root, stored))
	if err != nil {
		t.Fatal("receipt lost prepared file needed for retry", err)
	}
	var calls atomic.Int32
	var group sync.WaitGroup
	start := make(chan struct{})
	started := time.Now().Add(-time.Second)
	for i := 0; i < 4; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			result, err := f.tasks.Approve(ctx, f.owner, f.run.ID, f.run.ProposalDigest, func(ctx context.Context, tx *sql.Tx, owner string, before ai.NoteSnapshot, after ai.Proposal) (int, error) {
				calls.Add(1)
				return f.write(ctx, tx, owner, before, after)
			})
			if err != nil || result.ResultNoteID != f.run.Proposal.Transfer.ResultNoteID || result.ResultUSN <= 10 {
				t.Error("copy approval/replay", err, result.ResultNoteID, result.ResultUSN)
			}
		}()
	}
	close(start)
	group.Wait()
	if calls.Load() != 1 {
		t.Fatal("multiple transactions created the same copy")
	}
	var title, body, path string
	var markdown, star, blog, top, recommend bool
	var created time.Time
	var receipts, tagCount, targetCount, histories, indexed int
	if err = f.db.QueryRow(`SELECT n.title,c.content,n.is_markdown,n.is_star,n.is_blog,n.is_top,n.is_recommend,n.created_time,a.path,
 (SELECT count(*) FROM ai_file_copies WHERE run_id=$2),(SELECT count FROM note_tags WHERE user_id=$3 AND tag='keep'),
 (SELECT number_notes FROM notebooks WHERE id=$4),(SELECT count(*) FROM note_content_histories WHERE id=$1),(SELECT count(*) FROM note_images WHERE note_id=$1 AND image_id=$5)
 FROM notes n JOIN note_contents c ON c.id=n.id JOIN attachs a ON a.note_id=n.id WHERE n.id=$1`, f.run.Proposal.Transfer.ResultNoteID, f.run.ID, f.owner, f.target, f.image).Scan(&title, &body, &markdown, &star, &blog, &top, &recommend, &created, &path, &receipts, &tagCount, &targetCount, &histories, &indexed); err != nil {
		t.Fatal(err)
	}
	if title != "Original title" || !markdown || !star || blog || top || recommend || created.Before(started) || path != stored || receipts != 0 || tagCount != 2 || targetCount != 1 || histories != 0 || indexed != 1 {
		t.Fatal("copy metadata, references, counts or receipts incorrect")
	}
	newID := f.run.Proposal.Transfer.Attachments[0].ResultID
	var policy bool
	if err = f.db.QueryRow(`SELECT block_external_media FROM notes WHERE id=$1`, f.run.Proposal.Transfer.ResultNoteID).Scan(&policy); err != nil || !policy {
		t.Fatal("copy dropped media policy", err)
	}
	if !strings.Contains(body, "download?attachId="+newID) || !strings.Contains(body, "Plain ID: "+f.attachment) {
		t.Fatal("attachment URLs or ordinary text were mapped incorrectly")
	}
	if !strings.Contains(body, "[Absolute](/api2/attachments/download?attachId="+newID+")") || !strings.Contains(body, "[Foreign](https://foreign.example/api2/attachments/download?attachId="+f.attachment+")") {
		t.Fatal("absolute copy URLs lost independence or rewrote a foreign URL")
	}
	final, err := os.Stat(filepath.Join(f.root, stored))
	if err != nil || !os.SameFile(prepared, final) {
		t.Fatal("retry replaced the prepared file", err)
	}
	var sourceCreated, sourceUpdated time.Time
	var sourceBody string
	var sourceUSN int
	if err = f.db.QueryRow(`SELECT n.usn,n.created_time,n.updated_time,c.content FROM notes n JOIN note_contents c ON c.id=n.id WHERE n.id=$1`, f.source).Scan(&sourceUSN, &sourceCreated, &sourceUpdated, &sourceBody); err != nil || sourceUSN != 10 || sourceCreated.Year() != 2019 || sourceUpdated.Year() != 2020 || sourceBody != f.body {
		t.Fatal("copy changed original", err)
	}
	if err = os.Remove(filepath.Join(f.root, f.original)); err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(filepath.Join(f.root, stored))
	if err != nil || !bytes.Equal(actual, f.bytes) {
		t.Fatal("original deletion damaged copied attachment", err)
	}
}

func TestAICopyMissingOrChangedFilesNeverPartiallyCommit(t *testing.T) {
	for _, kind := range []string{"missing", "size", "limit", "zero-limit"} {
		t.Run(kind, func(t *testing.T) {
			f := newAICopyFixture(t)
			f.reserve(t)
			limit := ai.MaxTransferAttachmentBytes
			switch kind {
			case "missing":
				if err := os.Remove(filepath.Join(f.root, f.original)); err != nil {
					t.Fatal(err)
				}
			case "size":
				if err := os.WriteFile(filepath.Join(f.root, f.original), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "limit":
				limit = int64(len(f.bytes) - 1)
			case "zero-limit":
				limit = 0
			}
			_, err := f.tasks.Approve(context.Background(), f.owner, f.run.ID, f.run.ProposalDigest, func(ctx context.Context, tx *sql.Tx, owner string, _ ai.NoteSnapshot, after ai.Proposal) (int, error) {
				return WriteAICopy(ctx, tx, owner, f.run.ID, *after.Transfer, f.root, limit)
			})
			if err == nil || kind == "missing" && !errors.Is(err, notefiles.ErrCopyMissing) || kind == "size" && !errors.Is(err, notefiles.ErrCopyInvalid) {
				t.Fatal("copy failure not reported", err)
			}
			if kind == "missing" || kind == "size" {
				var attachment *ai.AttachmentError
				if !errors.As(err, &attachment) || attachment.ID != f.attachment || strings.Contains(err.Error(), f.root) {
					t.Fatal("copy error lost source ID or leaked a path", err)
				}
			}
			f.assertUncommitted(t)
		})
	}
}

func TestAICopyPreservesRichText(t *testing.T) {
	f := newAICopyFixture(t, true)
	f.reserve(t)
	r, err := f.tasks.Approve(context.Background(), f.owner, f.run.ID, f.run.ProposalDigest, f.write)
	if err != nil {
		t.Fatal(err)
	}
	var body string
	var markdown bool
	if err = f.db.QueryRow(`SELECT n.is_markdown,c.content FROM notes n JOIN note_contents c ON c.id=n.id WHERE n.id=$1`, r.ResultNoteID).Scan(&markdown, &body); err != nil {
		t.Fatal(err)
	}
	expected := strings.Replace(f.body, f.attachment, f.run.Proposal.Transfer.Attachments[0].ResultID, 1)
	if markdown || body != expected {
		t.Fatal("copy converted or rewrote rich text unexpectedly")
	}
}

func TestAICopyReceiptRecoveryPostgres(t *testing.T) {
	for _, kind := range []string{"uncommitted", "callback-failure", "current-reference", "history-reference", "account-deleted"} {
		t.Run(kind, func(t *testing.T) {
			f := newAICopyFixture(t)
			f.reserve(t)
			p := f.run.Proposal.Transfer
			id := p.Attachments[0].ResultID
			copied, err := notefiles.CopyAttachment(context.Background(), f.root, f.owner, id, f.original, int64(len(f.bytes)))
			if err != nil {
				t.Fatal(err)
			}
			called := 0
			cleanup := func(owner, fileID string) error {
				called++
				return notefiles.RemovePreparedCopy(f.root, owner, fileID)
			}
			if err = f.tasks.CleanupCopyFiles(context.Background(), cleanup); err != nil || called != 0 {
				t.Fatal("fresh receipt was cleaned", err)
			}
			f.exec(t, `UPDATE ai_file_copies SET created_at=now()-interval '2 days' WHERE id=$1`, id)
			switch kind {
			case "current-reference":
				f.exec(t, `INSERT INTO attachs(id,note_id,upload_user_id,path) VALUES($1,$2,$3,$4)`, id, f.source, f.owner, copied.Path)
			case "history-reference":
				raw, err := json.Marshal([]info.EachHistory{{AttachmentRecords: []info.Attach{{AttachId: bson.ObjectIdHex(id), NoteId: bson.ObjectIdHex(p.ResultNoteID), Path: copied.Path}}}})
				if err != nil {
					t.Fatal(err)
				}
				f.exec(t, `INSERT INTO note_content_histories(id,user_id,histories) VALUES($1,$2,$3)`, p.ResultNoteID, f.owner, string(raw))
			case "callback-failure":
				injected := errors.New("filesystem temporarily unavailable")
				if err = f.tasks.CleanupCopyFiles(context.Background(), func(string, string) error { return injected }); err != injected {
					t.Fatal("cleanup failure not retryable", err)
				}
			case "account-deleted":
				f.exec(t, `DELETE FROM users WHERE id=$1`, f.owner)
			}
			for i := 0; i < 2; i++ {
				if err = f.tasks.CleanupCopyFiles(context.Background(), cleanup); err != nil {
					t.Fatal("receipt cleanup retry failed", err)
				}
			}
			var count int
			if err = f.db.QueryRow(`SELECT count(*) FROM ai_file_copies WHERE id=$1`, id).Scan(&count); err != nil || count != 0 {
				t.Fatal("cleaned receipt retained", err)
			}
			_, err = os.Stat(filepath.Join(f.root, copied.Path))
			protected := kind == "current-reference" || kind == "history-reference"
			if protected && (err != nil || called != 0) || !protected && (!os.IsNotExist(err) || called != 1) {
				t.Fatal("committed file removed or uncommitted file retained", called, err)
			}
		})
	}
}
