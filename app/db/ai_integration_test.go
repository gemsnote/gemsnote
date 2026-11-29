package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/redis/go-redis/v9"
	"gopkg.in/mgo.v2/bson"
)

func TestAIApprovalTransaction(t *testing.T) {
	const dsn = "postgres://ai_test:ai_test@127.0.0.1:16432/ai_test?sslmode=disable"
	if os.Getenv("GEMSNOTE_AI_TEST_POSTGRES") != dsn {
		t.Skip("requires disposable AI PostgreSQL on port 16432")
	}
	database, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	database.SetMaxOpenConns(1)
	schema := "ai_test_" + bson.NewObjectId().Hex()
	if _, err = database.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	defer database.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
	if _, err = database.Exec(`SET search_path TO ` + schema); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../database/schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(stripScriptTransactionBoundaries(string(raw)) + ai.Schema + ai.TaskSchema); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, other, note, notebook := bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex()
	oldImage, newImage, foreignImage := bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex()
	beforeBody := "before body ![old](/api2/file/getImage?fileId=" + oldImage + ")"
	afterBody := "after body ![new](/api2/file/getImage?fileId=" + newImage + ") ![foreign](/api2/file/getImage?fileId=" + foreignImage + ")"
	if _, err = database.Exec(`INSERT INTO users(id,email,username,flag,usn) VALUES($1,'fixture@example.test','fixture','A',10),($2,'other@example.test','other','A',10)`, owner, other); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO notebooks(id,user_id,title) VALUES($1,$2,'fixture')`, notebook, owner); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO notes(id,user_id,notebook_id,title,usn,is_markdown,tags) VALUES($1,$2,$3,'before',10,true,ARRAY['old']);`, note, owner, notebook); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO note_contents(id,user_id,content) VALUES($1,$2,$3)`, note, owner, beforeBody); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO files(id,user_id) VALUES($1,$4),($2,$4),($3,$5)`, oldImage, newImage, foreignImage, owner, other); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`UPDATE files SET upload_state='pending' WHERE id=$1`, newImage); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO note_images(id,note_id,image_id) VALUES($1,$2,$3)`, bson.NewObjectId().Hex(), note, oldImage); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO note_tags(id,user_id,tag,usn,count) VALUES($1,$2,'old',9,1)`, bson.NewObjectId().Hex(), owner); err != nil {
		t.Fatal(err)
	}
	profiles := ai.Profiles{DB: database, Keys: ai.Keyring{Active: "v1", Keys: map[string][]byte{"v1": bytes.Repeat([]byte{1}, 32)}}, Policy: ai.OutboundPolicy{Origins: []string{"https://models.example"}}}
	key := "fixture-key"
	profile, err := profiles.Save(ctx, owner, ai.Profile{Label: "fixture", APIStyle: "openai-chat", Model: "fixture", BaseURL: "https://models.example/v1", ContextLimit: 32768}, &key)
	if err != nil {
		t.Fatal(err)
	}
	tasks := ai.Tasks{DB: database}
	if _, err = tasks.NewSession(ctx, other, note, profile.ID, profile.Version, ai.Scope{}); err != ai.ErrTaskNotFound {
		t.Fatal("cross-account session", err)
	}
	session, err := tasks.NewSession(ctx, owner, note, profile.ID, profile.Version, ai.Scope{})
	if err != nil {
		t.Fatal(err)
	}
	limited := tasks
	limited.Limits = ai.DefaultLimits()
	limited.Limits.MaxSessions = 1
	if _, err = limited.NewSession(ctx, owner, note, profile.ID, profile.Version, ai.Scope{}); err != ai.ErrTaskLimit {
		t.Fatal("session budget ignored", err)
	}
	request := ai.StartRequest{RequestID: "fixture-request-1", Message: "improve", USN: 10, IncludeContent: true}
	id, err := tasks.Start(ctx, owner, session.ID, request)
	if err != nil {
		t.Fatal(err)
	}
	if same, err := tasks.Start(ctx, owner, session.ID, request); err != nil || same != id {
		t.Fatal("request replay failed", err)
	}
	limitRequest := request
	limitRequest.RequestID = "fixture-over-limit"
	limited.Limits.DailyRuns = 1
	if _, err = limited.Start(ctx, owner, session.ID, limitRequest); err != ai.ErrTaskLimit {
		t.Fatal("daily run budget ignored", err)
	}
	if same, err := limited.Start(ctx, owner, session.ID, request); err != nil || same != id {
		t.Fatal("budget blocked idempotent replay", err)
	}
	limited.Limits.DailyRuns = 100
	limited.Limits.ActiveRuns = 1
	if _, err = limited.Start(ctx, owner, session.ID, limitRequest); err != ai.ErrTaskLimit {
		t.Fatal("active run budget ignored", err)
	}
	request.Message = "different"
	if _, err = tasks.Start(ctx, owner, session.ID, request); err != ai.ErrTaskConflict {
		t.Fatal("idempotency key reused", err)
	}
	if _, err = tasks.Get(ctx, other, id); err != ai.ErrTaskNotFound {
		t.Fatal("foreign task disclosed", err)
	}
	w, err := tasks.Claim(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tasks.Claim(ctx, id); err != ai.ErrTaskConflict {
		t.Fatal("duplicate claim", err)
	}
	if err = tasks.Finish(ctx, w, "proposal", &ai.Proposal{Title: "after", Content: afterBody, Tags: []string{"new"}}, 10, 5, ""); err != nil {
		t.Fatal(err)
	}
	r, err := tasks.Get(ctx, owner, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tasks.Approve(ctx, owner, id, "incorrect", nil); err == nil {
		t.Fatal("invalid approval accepted")
	}
	history := info.EachHistory{HistoryId: bson.NewObjectId(), UpdatedUserId: bson.ObjectIdHex(owner), UpdatedTime: time.Now(), Content: beforeBody, IsMarkdown: true, FilesComplete: true, Files: []info.NoteFile{{FileId: oldImage, Type: "image/png"}}}
	write := func(ctx context.Context, tx *sql.Tx, owner string, before ai.NoteSnapshot, after ai.Proposal) (int, error) {
		return WriteAINote(ctx, tx, owner, before, after, history)
	}
	rollback := errors.New("injected rollback")
	if _, err = tasks.Approve(ctx, owner, id, r.ProposalDigest, func(ctx context.Context, tx *sql.Tx, owner string, before ai.NoteSnapshot, after ai.Proposal) (int, error) {
		if _, e := write(ctx, tx, owner, before, after); e != nil {
			return 0, e
		}
		return 0, rollback
	}); err != rollback {
		t.Fatal("rollback injection", err)
	}
	var content string
	database.QueryRow(`SELECT content FROM note_contents WHERE id=$1`, note).Scan(&content)
	if content != beforeBody {
		t.Fatal("partial write survived rollback")
	}
	var rolledPolicy bool
	if err = database.QueryRow(`SELECT block_external_media FROM notes WHERE id=$1`, note).Scan(&rolledPolicy); err != nil || rolledPolicy {
		t.Fatal("policy escaped rolled-back approval", err)
	}
	var indexedImage string
	if err = database.QueryRow(`SELECT image_id FROM note_images WHERE note_id=$1`, note).Scan(&indexedImage); err != nil || indexedImage != oldImage {
		t.Fatal("image membership survived rollback", err)
	}
	var oldCount int
	var oldDeleted bool
	if err = database.QueryRow(`SELECT count,is_deleted FROM note_tags WHERE user_id=$1 AND tag='old'`, owner).Scan(&oldCount, &oldDeleted); err != nil || oldCount != 1 || oldDeleted {
		t.Fatal("tag update survived rollback", err)
	}
	var imageState string
	if err = database.QueryRow(`SELECT upload_state FROM files WHERE id=$1`, newImage).Scan(&imageState); err != nil || imageState != "pending" {
		t.Fatal("image retention survived rollback", err)
	}
	if _, err = database.Exec(`UPDATE files SET upload_state='deleting' WHERE id=$1`, newImage); err != nil {
		t.Fatal(err)
	}
	if _, err = tasks.Approve(ctx, owner, id, r.ProposalDigest, write); err != ai.ErrNoteChanged {
		t.Fatal("accepted a concurrently cleaned image", err)
	}
	if _, err = database.Exec(`UPDATE files SET upload_state='pending' WHERE id=$1`, newImage); err != nil {
		t.Fatal(err)
	}
	var executions atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, e := tasks.Approve(ctx, owner, id, r.ProposalDigest, func(ctx context.Context, tx *sql.Tx, owner string, before ai.NoteSnapshot, after ai.Proposal) (int, error) {
				executions.Add(1)
				return write(ctx, tx, owner, before, after)
			})
			if e != nil || result.ResultUSN <= 10 {
				t.Error("approval failed", e)
			}
		}()
	}
	wg.Wait()
	if executions.Load() != 1 {
		t.Fatal("duplicate note write", executions.Load())
	}
	var title string
	var usn int
	database.QueryRow(`SELECT title,usn FROM notes WHERE id=$1`, note).Scan(&title, &usn)
	database.QueryRow(`SELECT content FROM note_contents WHERE id=$1`, note).Scan(&content)
	if title != "after" || content != afterBody || usn <= 10 {
		t.Fatal("note not saved")
	}
	var mediaPolicy bool
	if err = database.QueryRow(`SELECT block_external_media FROM notes WHERE id=$1`, note).Scan(&mediaPolicy); err != nil || !mediaPolicy {
		t.Fatal("AI body did not persist media protection", err)
	}
	if err = database.QueryRow(`SELECT image_id FROM note_images WHERE note_id=$1`, note).Scan(&indexedImage); err != nil || indexedImage != newImage {
		t.Fatal("new image membership not saved", err)
	}
	var imageCount int
	if err = database.QueryRow(`SELECT count(*) FROM note_images WHERE note_id=$1`, note).Scan(&imageCount); err != nil || imageCount != 1 {
		t.Fatal("foreign image indexed", err)
	}
	if err = database.QueryRow(`SELECT count(*) FROM files WHERE id=$1`, oldImage).Scan(&imageCount); err != nil || imageCount != 1 {
		t.Fatal("history image original removed", err)
	}
	if err = database.QueryRow(`SELECT upload_state FROM files WHERE id=$1`, newImage).Scan(&imageState); err != nil || imageState != "retained" {
		t.Fatal("new image not protected from cleanup", err)
	}
	var oldUSN, newCount int
	if err = database.QueryRow(`SELECT count,is_deleted,usn FROM note_tags WHERE user_id=$1 AND tag='old'`, owner).Scan(&oldCount, &oldDeleted, &oldUSN); err != nil || oldCount != 0 || !oldDeleted || oldUSN <= 10 {
		t.Fatal("removed tag not tombstoned for sync", err)
	}
	if err = database.QueryRow(`SELECT count FROM note_tags WHERE user_id=$1 AND tag='new' AND NOT is_deleted`, owner).Scan(&newCount); err != nil || newCount != 1 {
		t.Fatal("new tag count incorrect", err)
	}
	var staleTag bool
	if err = database.QueryRow(`SELECT 'old'=ANY(tags) FROM tags WHERE id=$1`, owner).Scan(&staleTag); err != nil || staleTag {
		t.Fatal("unused tag retained in legacy index", err)
	}
	var historiesRaw []byte
	database.QueryRow(`SELECT histories FROM note_content_histories WHERE id=$1`, note).Scan(&historiesRaw)
	var histories []info.EachHistory
	if json.Unmarshal(historiesRaw, &histories) != nil || len(histories) != 1 || histories[0].Content != beforeBody || len(histories[0].Files) != 1 || histories[0].Files[0].FileId != oldImage {
		t.Fatal("history not atomic")
	}
	if result, err := tasks.Cancel(ctx, owner, id, false); err != nil || result.Status != "completed" {
		t.Fatal("cancel rolled back committed result", err)
	}
	request.RequestID = "fixture-request-2"
	request.USN = usn
	id2, err := tasks.Start(ctx, owner, session.ID, request)
	if err != nil {
		t.Fatal(err)
	}
	w2, err := tasks.Claim(ctx, id2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tasks.Cancel(ctx, owner, id2, false); err != nil {
		t.Fatal(err)
	}
	if err = tasks.Finish(ctx, w2, "late", nil, 0, 0, ""); err != ai.ErrTaskConflict {
		t.Fatal("late worker overwrote cancellation", err)
	}
	t.Run("transactional transfer move", func(t *testing.T) {
		started := time.Now().UTC().Add(-time.Second)
		exec := func(query string, args ...interface{}) {
			t.Helper()
			if _, err := database.Exec(query, args...); err != nil {
				t.Fatal(err)
			}
		}
		from, target, source, attach := bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex()
		body := "<p>Original rich text</p>"
		exec(`INSERT INTO notebooks(id,user_id,title,usn,number_notes) VALUES($1,$3,'Move source',1,99),($2,$3,'Move target',2,99)`, from, target, owner)
		exec(`INSERT INTO notes(id,user_id,notebook_id,title,tags,is_markdown,is_star,attach_num,usn,created_time,updated_time) VALUES($1,$2,$3,'Move original',ARRAY['move-tag',' keep spaces ',''],false,true,1,1,'2019-01-01','2020-01-01')`, source, owner, from)
		exec(`INSERT INTO note_contents(id,user_id,content,abstract) VALUES($1,$2,$3,'Keep unchanged')`, source, owner, body)
		exec(`INSERT INTO attachs(id,note_id,upload_user_id,title,path,size) VALUES($1,$2,$3,'Original attachment','files/original.dat',12)`, attach, source, owner)
		// The source is a different note from the current conversation anchor.
		sess, err := tasks.NewSession(ctx, owner, note, profile.ID, profile.Version, ai.Scope{NotebookIDs: []string{from, target}, AllowTransfers: true})
		if err != nil {
			t.Fatal(err)
		}
		id, err := tasks.Start(ctx, owner, sess.ID, ai.StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Move the authorized source", USN: usn})
		if err != nil {
			t.Fatal(err)
		}
		work, err := tasks.Claim(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		proposal, err := tasks.PlanTransfer(ctx, work, "move", source, target)
		if err != nil {
			t.Fatal(err)
		}
		if err = tasks.Finish(ctx, work, "Review move", &proposal, 10, 5, ""); err != nil {
			t.Fatal(err)
		}
		pending, err := tasks.Get(ctx, owner, id)
		if err != nil {
			t.Fatal(err)
		}
		manifest := info.EachHistory{HistoryId: bson.NewObjectId(), UpdatedUserId: bson.ObjectIdHex(owner), Content: body, IsMarkdown: false, FilesComplete: true, AttachmentRecords: []info.Attach{{AttachId: bson.ObjectIdHex(attach), NoteId: bson.ObjectIdHex(source), UploadUserId: bson.ObjectIdHex(owner), Path: "files/original.dat", Size: 12}}}
		writer := func(ctx context.Context, tx *sql.Tx, account string, _ ai.NoteSnapshot, after ai.Proposal) (int, error) {
			return WriteAIMove(ctx, tx, account, *after.Transfer, manifest)
		}
		// Failure after all business mutations must roll back the move, counts,
		// history and approval result together, without normalizing source tags.
		if _, err = tasks.Approve(ctx, owner, id, pending.ProposalDigest, func(ctx context.Context, tx *sql.Tx, owner string, before ai.NoteSnapshot, after ai.Proposal) (int, error) {
			if _, err := writer(ctx, tx, owner, before, after); err != nil {
				return 0, err
			}
			return 0, rollback
		}); err != rollback {
			t.Fatal("move rollback injection", err)
		}
		var book string
		var histories, tagCount int
		if err = database.QueryRow(`SELECT notebook_id,(SELECT count(*) FROM note_content_histories WHERE id=$1),(SELECT count(*) FROM note_tags WHERE user_id=$2 AND tag='move-tag') FROM notes WHERE id=$1`, source, owner).Scan(&book, &histories, &tagCount); err != nil || book != from || histories != 0 || tagCount != 0 {
			t.Fatal("partial move survived rollback", err)
		}
		var calls atomic.Int32
		var group sync.WaitGroup
		for i := 0; i < 4; i++ {
			group.Add(1)
			go func() {
				defer group.Done()
				result, err := tasks.Approve(ctx, owner, id, pending.ProposalDigest, func(ctx context.Context, tx *sql.Tx, owner string, before ai.NoteSnapshot, after ai.Proposal) (int, error) {
					calls.Add(1)
					return writer(ctx, tx, owner, before, after)
				})
				if err != nil || result.ResultNoteID != source || result.ResultUSN <= 1 {
					t.Error("move approval", result.ResultNoteID, result.ResultUSN, err)
				}
			}()
		}
		group.Wait()
		if calls.Load() != 1 {
			t.Fatal("move executed more than once")
		}
		var title, actualBody, abstract, path string
		var markdown, starred, tagsPreserved bool
		var created, updated time.Time
		if err = database.QueryRow(`SELECT n.notebook_id,n.title,c.content,c.abstract,n.tags=ARRAY['move-tag',' keep spaces ',''],n.is_markdown,n.is_star,n.created_time,n.updated_time,a.path FROM notes n JOIN note_contents c ON c.id=n.id JOIN attachs a ON a.note_id=n.id WHERE n.id=$1 AND a.id=$2`, source, attach).Scan(&book, &title, &actualBody, &abstract, &tagsPreserved, &markdown, &starred, &created, &updated, &path); err != nil || book != target || title != "Move original" || actualBody != body || abstract != "Keep unchanged" || !tagsPreserved || markdown || !starred || created.Year() != 2019 || updated.Before(started) || path != "files/original.dat" {
			t.Fatal("move altered content, format, identity, files or creation time", err)
		}
		var sourceCount, targetCount, sourceUSN, targetUSN int
		if err = database.QueryRow(`SELECT a.number_notes,b.number_notes,a.usn,b.usn FROM notebooks a CROSS JOIN notebooks b WHERE a.id=$1 AND b.id=$2`, from, target).Scan(&sourceCount, &targetCount, &sourceUSN, &targetUSN); err != nil || sourceCount != 0 || targetCount != 1 || sourceUSN <= 1 || targetUSN <= 2 {
			t.Fatal("notebook counts or sync versions were not updated", err)
		}
		var raw []byte
		if err = database.QueryRow(`SELECT histories FROM note_content_histories WHERE id=$1`, source).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var history []info.EachHistory
		if json.Unmarshal(raw, &history) != nil || len(history) != 1 || history[0].Content != body || len(history[0].AttachmentRecords) != 1 || history[0].AttachmentRecords[0].AttachId.Hex() != attach {
			t.Fatal("move history lost source attachment manifest")
		}
		var anchorUSN int
		if err = database.QueryRow(`SELECT usn FROM notes WHERE id=$1`, note).Scan(&anchorUSN); err != nil || anchorUSN != usn {
			t.Fatal("moving another note changed the anchor", err)
		}
	})
	t.Run("authorized context", func(t *testing.T) {
		allowedBook, outsideBook, foreignBook := bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex()
		first, second, outside, foreign := bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex()
		exec := func(query string, args ...interface{}) {
			t.Helper()
			if _, err := database.Exec(query, args...); err != nil {
				t.Fatal(err)
			}
		}
		exec(`INSERT INTO notebooks(id,user_id,title) VALUES($1,$4,'Allowed'),($2,$4,'Outside'),($3,$5,'Foreign')`, allowedBook, outsideBook, foreignBook, owner, other)
		exec(`INSERT INTO notes(id,user_id,notebook_id,title,tags,usn,is_markdown) VALUES($1,$5,$6,'scope one',ARRAY['alpha','beta'],1,true),($2,$5,$6,'scope two',ARRAY['alpha'],1,true),($3,$5,$7,'scope outside',ARRAY['alpha','beta'],1,true),($4,$8,$6,'scope foreign',ARRAY['alpha','beta'],1,true)`, first, second, outside, foreign, owner, allowedBook, outsideBook, other)
		exec(`INSERT INTO note_contents(id,user_id,content) VALUES($1,$5,$7),($2,$5,'second'),($3,$5,'outside secret'),($4,$6,'foreign secret')`, first, second, outside, foreign, owner, other, strings.Repeat("段", 9001)+"ONLY_BODY_TOKEN")
		if _, err := tasks.NewSession(ctx, owner, note, profile.ID, profile.Version, ai.Scope{NotebookIDs: []string{foreignBook}}); err != ai.ErrTaskNotFound {
			t.Fatal("foreign notebook authorized", err)
		}
		page, err := tasks.AvailableNotebooks(ctx, owner, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, book := range page.Items {
			if book.ID == foreignBook {
				t.Fatal("foreign notebook listed")
			}
		}
		newRun := func(include bool) (ai.Session, ai.Work) {
			t.Helper()
			sess, err := tasks.NewSession(ctx, owner, note, profile.ID, profile.Version, ai.Scope{NotebookIDs: []string{allowedBook}, IncludeContent: include})
			if err != nil {
				t.Fatal(err)
			}
			id, err := tasks.Start(ctx, owner, sess.ID, ai.StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "use the authorized notes", USN: usn, IncludeContent: true})
			if err != nil {
				t.Fatal(err)
			}
			work, err := tasks.Claim(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			return sess, work
		}
		metaSession, meta := newRun(false)
		page1, err := tasks.SearchContext(ctx, meta, "scope", nil, "", 1)
		if err != nil || len(page1.Notes) != 1 || !page1.HasMore || page1.NextCursor == "" {
			t.Fatal("metadata search page", page1, err)
		}
		page2, err := tasks.SearchContext(ctx, meta, "scope", nil, page1.NextCursor, 1)
		if err != nil || len(page2.Notes) != 1 || page2.HasMore || page2.Notes[0].NoteID == page1.Notes[0].NoteID {
			t.Fatal("search cursor", page2, err)
		}
		filtered, err := tasks.SearchContext(ctx, meta, "scope", []string{"alpha", "beta"}, "", 10)
		if err != nil || len(filtered.Notes) != 1 || filtered.Notes[0].NoteID != first {
			t.Fatal("AND tag filter or ownership", filtered, err)
		}
		filtered, err = tasks.SearchContext(ctx, meta, "", []string{"alpha", "beta"}, "", 10)
		if err != nil || len(filtered.Notes) != 1 {
			t.Fatal("tag-only search", filtered, err)
		}
		bodyOnly, err := tasks.SearchContext(ctx, meta, "ONLY_BODY_TOKEN", nil, "", 10)
		if err != nil || len(bodyOnly.Notes) != 0 {
			t.Fatal("metadata scope searched bodies", err)
		}
		read, err := tasks.ReadContext(ctx, meta, first, 0)
		if err != nil || read.Content != "" || read.HasMore {
			t.Fatal("metadata scope leaked body", err)
		}
		if _, err = tasks.ReadContext(ctx, meta, note, 0); err != ai.ErrTask {
			t.Fatal("current note context bypass", err)
		}
		if _, err = tasks.ReadContext(ctx, meta, outside, 0); err != ai.ErrTaskNotFound {
			t.Fatal("unselected notebook read", err)
		}
		if _, err = tasks.ReadContext(ctx, meta, foreign, 0); err != ai.ErrTaskNotFound {
			t.Fatal("foreign owner read", err)
		}
		if _, err = tasks.Cancel(ctx, owner, meta.Run.ID, false); err != nil {
			t.Fatal(err)
		}
		bodySession, body := newRun(true)
		forged := body
		forged.Run.SessionID = metaSession.ID
		if _, err := tasks.ReadContext(ctx, forged, first, 0); err != ai.ErrTaskConflict {
			t.Fatal("lease accepted another session scope", err)
		}
		chunk, err := tasks.ReadContext(ctx, body, first, 0)
		if err != nil || len([]rune(chunk.Content)) != 8000 || chunk.NextOffset != 8000 || !chunk.HasMore {
			t.Fatal("unicode chunk", err)
		}
		tail, err := tasks.ReadContext(ctx, body, first, chunk.NextOffset)
		if err != nil || tail.HasMore || !strings.HasSuffix(tail.Content, "ONLY_BODY_TOKEN") {
			t.Fatal("remaining body chunk", err)
		}
		exec(`UPDATE notes SET usn=2 WHERE id=$1`, first)
		if _, err = tasks.ReadContext(ctx, body, first, 8000); err != ai.ErrNoteChanged {
			t.Fatal("mixed versions across content chunks", err)
		}
		if err = tasks.ValidateContext(ctx, body); err != ai.ErrNoteChanged {
			t.Fatal("stale reference allowed another model request", err)
		}
		exec(`UPDATE notes SET usn=1 WHERE id=$1`, first)
		bodyOnly, err = tasks.SearchContext(ctx, body, "ONLY_BODY_TOKEN", nil, "", 10)
		if err != nil || len(bodyOnly.Notes) != 1 {
			t.Fatal("authorized body search", err)
		}
		limited := tasks
		limited.Limits = ai.DefaultLimits()
		limited.Limits.MaxReadNotes = 1
		if _, err = limited.SearchContext(ctx, body, "scope", nil, "", 10); err != ai.ErrTaskLimit {
			t.Fatal("read budget ignored", err)
		}
		var references int
		if err = database.QueryRow(`SELECT count(*) FROM ai_context_references WHERE run_id=$1`, body.Run.ID).Scan(&references); err != nil || references != 1 {
			t.Fatal("failed search retained partial references", err)
		}
		if err = tasks.Finish(ctx, body, "based on authorized context", &ai.Proposal{Title: "context title", Content: body.Run.Snapshot.Content, Tags: body.Run.Snapshot.Tags}, 20, 10, ""); err != nil {
			t.Fatal(err)
		}
		pending, err := tasks.Get(ctx, owner, body.Run.ID)
		if err != nil {
			t.Fatal(err)
		}
		listed, err := tasks.Sessions(ctx, owner, note)
		if err != nil {
			t.Fatal(err)
		}
		foundActive := false
		for _, s := range listed {
			if s.ID == bodySession.ID && s.ActiveRunID == body.Run.ID && s.Scope.IncludeContent {
				foundActive = true
			}
		}
		if !foundActive {
			t.Fatal("active scoped proposal missing from session list")
		}
		competing, err := tasks.NewSession(ctx, owner, note, profile.ID, profile.Version, ai.Scope{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tasks.Start(ctx, owner, competing.ID, ai.StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "do not charge while another proposal is pending", USN: usn, IncludeContent: true}); err != ai.ErrTaskConflict {
			t.Fatal("new task accepted despite another pending proposal", err)
		}
		exec(`UPDATE notes SET usn=2 WHERE id=$1`, first)
		if _, err = tasks.Approve(ctx, owner, body.Run.ID, pending.ProposalDigest, func(context.Context, *sql.Tx, string, ai.NoteSnapshot, ai.Proposal) (int, error) {
			t.Error("stale reference reached writer")
			return 0, nil
		}); err != ai.ErrNoteChanged {
			t.Fatal("stale reference approved", err)
		}
		exec(`UPDATE notes SET usn=1 WHERE id=$1`, first)
		exec(`UPDATE notes SET notebook_id=$2 WHERE id=$1`, first, outsideBook)
		if _, err = tasks.Get(ctx, owner, body.Run.ID); err != ai.ErrTaskNotFound {
			t.Fatal("revoked scope disclosed run", err)
		}
		if history, err := tasks.History(ctx, owner, bodySession.ID); err != nil || len(history) != 0 {
			t.Fatal("revoked scope disclosed history", err)
		}
		if _, err = tasks.Approve(ctx, owner, body.Run.ID, pending.ProposalDigest, func(context.Context, *sql.Tx, string, ai.NoteSnapshot, ai.Proposal) (int, error) {
			t.Error("revoked proposal reached writer")
			return 0, nil
		}); err != ai.ErrTaskNotFound {
			t.Fatal("revoked proposal approved", err)
		}
		if err = tasks.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		var status string
		if err = database.QueryRow(`SELECT status FROM ai_runs WHERE id=$1`, body.Run.ID).Scan(&status); err != nil || status != "failed" {
			t.Fatal("revoked run not invalidated", err)
		}
		for _, sess := range []ai.Session{metaSession, bodySession} {
			if err = tasks.DeleteSession(ctx, owner, sess.ID); err != nil {
				t.Fatal("cannot clear inaccessible session", err)
			}
		}
	})

	// Exercise the real provider adapter and agent loop, without a paid model.
	var modelRequests atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelRequests.Add(1)
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("model credential missing")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Review this draft.","tool_calls":[{"id":"call1","type":"function","function":{"name":"propose_note_updates","arguments":"{\"title\":\"worker draft\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`))
	}))
	defer model.Close()
	profiles.Policy.PrivateOrigins = []string{model.URL}
	modelProfile, err := profiles.Save(ctx, owner, ai.Profile{Label: "worker fixture", APIStyle: "openai-chat", Model: "fixture", BaseURL: model.URL, ContextLimit: 32768}, &key)
	if err != nil {
		t.Fatal(err)
	}
	budgetSession, err := tasks.NewSession(ctx, owner, note, modelProfile.ID, modelProfile.Version, ai.Scope{})
	if err != nil {
		t.Fatal(err)
	}
	budgetRequest := request
	budgetRequest.RequestID = "fixture-no-paid-request-over-budget"
	budgetID, err := tasks.Start(ctx, owner, budgetSession.ID, budgetRequest)
	if err != nil {
		t.Fatal(err)
	}
	budgetTasks := tasks
	budgetTasks.Limits = ai.DefaultLimits()
	budgetTasks.Limits.MaxInputTokens = 1024
	if err = (ai.Engine{Tasks: budgetTasks, Profiles: profiles}).Execute(ctx, budgetID); err != nil {
		t.Fatal(err)
	}
	budgetRun, err := tasks.Get(ctx, owner, budgetID)
	if err != nil || budgetRun.Status != "failed" || budgetRun.Error != "aiTaskLimit" || modelRequests.Load() != 0 {
		t.Fatal("over-budget task reached paid provider", budgetRun.Status, budgetRun.Error, err)
	}
	workerSession, err := tasks.NewSession(ctx, owner, note, modelProfile.ID, modelProfile.Version, ai.Scope{})
	if err != nil {
		t.Fatal(err)
	}
	request.RequestID = "fixture-worker-run"
	workerID, err := tasks.Start(ctx, owner, workerSession.ID, request)
	if err != nil {
		t.Fatal(err)
	}
	const redisURL = "redis://127.0.0.1:16391/0"
	if os.Getenv("GEMSNOTE_AI_TEST_REDIS") == redisURL {
		options, _ := redis.ParseURL(redisURL)
		redisClient := redis.NewClient(options)
		defer redisClient.Close()
		workerCtx, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- ai.RunWorker(workerCtx, database, redisClient, profiles, 1) }()
		defer func() {
			stop()
			if err := <-done; err != nil {
				t.Error("worker failed", err)
			}
		}()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			r, err = tasks.Get(ctx, owner, workerID)
			if err != nil {
				t.Fatal(err)
			}
			if r.Status == "awaiting_approval" || r.Status == "failed" {
				break
			}
			time.Sleep(30 * time.Millisecond)
		}
	} else {
		if err = (ai.Engine{Tasks: tasks, Profiles: profiles}).Execute(ctx, workerID); err != nil {
			t.Fatal(err)
		}
		r, err = tasks.Get(ctx, owner, workerID)
		if err != nil {
			t.Fatal(err)
		}
	}
	if r.Status != "awaiting_approval" || r.Proposal == nil || r.Proposal.Title != "worker draft" {
		t.Fatalf("agent did not produce proposal: %+v", r)
	}
	database.QueryRow(`SELECT title FROM notes WHERE id=$1`, note).Scan(&title)
	if title != "after" {
		t.Fatal("worker wrote without approval")
	}
	if _, err = database.Exec(`UPDATE note_contents SET content='concurrent body' WHERE id=$1`, note); err != nil {
		t.Fatal(err)
	}
	history.Content = afterBody
	if _, err = tasks.Approve(ctx, owner, workerID, r.ProposalDigest, write); err != ai.ErrNoteChanged {
		t.Fatal("concurrent body without USN change was overwritten", err)
	}
	if _, err = database.Exec(`UPDATE ai_runs SET proposal_expires=now()-interval '1 second' WHERE id=$1`, workerID); err != nil {
		t.Fatal(err)
	}
	if err = tasks.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if expired, err := tasks.Get(ctx, owner, workerID); err != nil || expired.ProposalStatus != "expired" || expired.Status != "failed" {
		t.Fatal("proposal did not expire", err)
	}
	if err = tasks.DeleteSession(ctx, owner, workerSession.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = tasks.Get(ctx, owner, workerID); err != ai.ErrTaskNotFound {
		t.Fatal("deleted session disclosed", err)
	}
	var message string
	if err = database.QueryRow(`SELECT message FROM ai_runs WHERE id=$1`, workerID).Scan(&message); err != nil || message != "" {
		t.Fatal("session deletion retained prompt", err)
	}
	// Retention must work for disabled users too, while keeping execution
	// tombstones so an old request cannot be executed again.
	if _, err = database.Exec(`UPDATE ai_sessions SET created_at=now()-interval '31 days' WHERE id=$1`, session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`UPDATE ai_runs SET updated_at=now()-interval '31 days' WHERE session_id=$1`, session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`UPDATE users SET flag='D' WHERE id=$1`, owner); err != nil {
		t.Fatal(err)
	}
	if err = tasks.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	var snapshot string
	if err = database.QueryRow(`SELECT message,snapshot::text FROM ai_runs WHERE id=$1`, id).Scan(&message, &snapshot); err != nil || message != "" || snapshot != "{}" {
		t.Fatal("retention failed", err)
	}
}
