package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/lib/pq"
	"gopkg.in/mgo.v2/bson"
)

const NotebookCopyJobSchema = `CREATE TABLE IF NOT EXISTS shared_notebook_copy_jobs (
 id CHAR(24) PRIMARY KEY, user_id CHAR(24) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 request_json JSONB NOT NULL, plan_json JSONB NOT NULL, root_id CHAR(24) NOT NULL, family_id CHAR(24) NOT NULL,
 next_index INTEGER NOT NULL DEFAULT 0, copied_notes INTEGER NOT NULL DEFAULT 0, total_notes INTEGER NOT NULL,
 complete BOOLEAN NOT NULL DEFAULT FALSE,cancel_requested BOOLEAN NOT NULL DEFAULT FALSE,cancelled BOOLEAN NOT NULL DEFAULT FALSE, created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
 CREATE INDEX IF NOT EXISTS idx_shared_notebook_copy_user ON shared_notebook_copy_jobs(user_id,updated_at);`

// Build a stable inventory, propagating query errors rather than mistaking a
// failed read for an empty notebook. Content is checked again when each item runs.
func NotebookCopySnapshot(owner, root string, children bool) ([]info.Notebook, []info.Note, error) {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return nil, nil, errors.New("saveFailed")
	}
	tx, err := p.db.BeginTx(context.Background(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`WITH RECURSIVE tree AS (
 SELECT id,parent_notebook_id,title,usn,is_private,ARRAY[id::text] path FROM notebooks WHERE id=$1 AND user_id=$2 AND NOT is_deleted AND NOT is_trash
 UNION ALL SELECT b.id,b.parent_notebook_id,b.title,b.usn,b.is_private,t.path||b.id::text FROM notebooks b JOIN tree t ON b.parent_notebook_id=t.id WHERE $3 AND b.user_id=$2 AND NOT b.is_deleted AND NOT b.is_trash AND NOT b.id::text=ANY(t.path))
 SELECT id,COALESCE(parent_notebook_id::text,''),title,usn,is_private FROM tree ORDER BY cardinality(path),id`, root, owner, children)
	if err != nil {
		return nil, nil, err
	}
	books := []info.Notebook{}
	ids := []string{}
	for rows.Next() {
		var id, parent, title string
		var usn int
		var private bool
		if err = rows.Scan(&id, &parent, &title, &usn, &private); err != nil {
			rows.Close()
			return nil, nil, err
		}
		book := info.Notebook{NotebookId: bson.ObjectIdHex(id), UserId: bson.ObjectIdHex(owner), Title: title, Usn: usn, IsPrivate: private}
		if parent != "" {
			book.ParentNotebookId = bson.ObjectIdHex(parent)
		}
		books = append(books, book)
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	rows, err = tx.Query(`SELECT id,notebook_id,usn FROM notes WHERE user_id=$1 AND notebook_id::text=ANY($2) AND NOT is_deleted AND NOT is_trash ORDER BY id`, owner, pq.Array(ids))
	if err != nil {
		return nil, nil, err
	}
	notes := []info.Note{}
	for rows.Next() {
		var id, book string
		var usn int
		if err = rows.Scan(&id, &book, &usn); err != nil {
			rows.Close()
			return nil, nil, err
		}
		notes = append(notes, info.Note{NoteId: bson.ObjectIdHex(id), NotebookId: bson.ObjectIdHex(book), UserId: bson.ObjectIdHex(owner), Usn: usn})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, nil, err
	}
	return books, notes, nil
}

type NotebookCopyStep struct {
	Kind      string
	Source    string
	Target    string
	Parent    string
	Title     string
	SourceUSN int
	TargetUSN int
	Update    bool
	Private   bool
}
type NotebookCopyJob struct {
	ID, User, Root, Family     string
	Request                    json.RawMessage
	Plan                       []NotebookCopyStep
	Next, Copied, Total        int
	Complete                   bool
	CancelRequested, Cancelled bool
}
type NotebookCopyReceipt struct {
	JobID     string
	Index     int
	TargetID  string
	SourceUSN int
}

func GetNotebookCopyJob(user, id string) (*NotebookCopyJob, error) {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return nil, errors.New("saveFailed")
	}
	j := &NotebookCopyJob{ID: id, User: user}
	var plan []byte
	err := p.db.QueryRow(`SELECT request_json,plan_json,root_id,family_id,next_index,copied_notes,total_notes,complete,cancel_requested,cancelled FROM shared_notebook_copy_jobs WHERE id=$1 AND user_id=$2`, id, user).Scan(&j.Request, &plan, &j.Root, &j.Family, &j.Next, &j.Copied, &j.Total, &j.Complete, &j.CancelRequested, &j.Cancelled)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(plan, &j.Plan); err != nil {
		return nil, err
	}
	return j, nil
}
func CreateNotebookCopyJob(j *NotebookCopyJob) error {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return errors.New("saveFailed")
	}
	plan, err := json.Marshal(j.Plan)
	if err != nil {
		return err
	}
	_, err = p.db.Exec(`INSERT INTO shared_notebook_copy_jobs(id,user_id,request_json,plan_json,root_id,family_id,total_notes) VALUES($1,$2,$3,$4,$5,$6,$7)`, j.ID, j.User, string(j.Request), string(plan), j.Root, j.Family, j.Total)
	return err
}

type copyJobExecutor interface {
	ExecContext(context.Context, string, ...interface{}) (sql.Result, error)
}

func advanceNotebookCopy(ctx context.Context, q copyJobExecutor, user string, receipt NotebookCopyReceipt, note bool) error {
	increment := 0
	if note {
		increment = 1
	}
	result, err := q.ExecContext(ctx, `UPDATE shared_notebook_copy_jobs SET next_index=next_index+1,copied_notes=copied_notes+$4,updated_at=now() WHERE id=$1 AND user_id=$2 AND next_index=$3 AND NOT complete`, receipt.JobID, user, receipt.Index, increment)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("conflict")
	}
	return nil
}
func AdvanceNotebookCopyJob(user string, receipt NotebookCopyReceipt, note bool) error {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return errors.New("saveFailed")
	}
	return advanceNotebookCopy(context.Background(), p.db, user, receipt, note)
}

// A metadata update and its receipt commit together, so a lost response never
// causes a second rename or overwrites a concurrent edit on retry.
func UpdateNotebookCopyStep(user string, step NotebookCopyStep, receipt NotebookCopyReceipt) error {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return errors.New("saveFailed")
	}
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var usn int
	if err = tx.QueryRow(`UPDATE users SET usn=usn+1 WHERE id=$1 RETURNING usn`, user).Scan(&usn); err != nil {
		return err
	}
	result, err := tx.Exec(`UPDATE notebooks SET title=$3,is_private=is_private OR $4,usn=$6 WHERE id=$1 AND user_id=$2 AND usn=$5 AND NOT is_deleted AND NOT is_trash`, step.Target, user, step.Title, step.Private, step.TargetUSN, usn)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("conflict")
	}
	if err = advanceNotebookCopy(context.Background(), tx, user, receipt, false); err != nil {
		return err
	}
	return tx.Commit()
}

func FinishNotebookCopyJob(j *NotebookCopyJob) error {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return errors.New("saveFailed")
	}
	if j.Next != len(j.Plan) || j.Copied != j.Total {
		return errors.New("notebookCopyIncomplete")
	}
	// One set-based check includes empty notebooks, empty bodies and provenance.
	var valid int
	err := p.db.QueryRow(`SELECT count(*) FROM shared_notebook_copy_jobs j CROSS JOIN LATERAL jsonb_array_elements(j.plan_json) s
 JOIN shared_copy_sources r ON r.user_id=j.user_id AND r.owner_id=j.request_json->>'ownerId' AND r.source_id=s->>'Source' AND r.target_id=s->>'Target' AND r.kind=s->>'Kind'
 LEFT JOIN notebooks b ON b.id=r.target_id AND b.user_id=j.user_id AND r.kind='notebook'
 LEFT JOIN notes n ON n.id=r.target_id AND n.user_id=j.user_id AND r.kind='note'
 LEFT JOIN note_contents c ON c.id=n.id AND c.user_id=n.user_id
 WHERE j.id=$1 AND j.user_id=$2 AND ((r.kind='notebook' AND NOT b.is_deleted AND NOT b.is_trash) OR (r.kind='note' AND NOT n.is_deleted AND NOT n.is_trash AND c.id IS NOT NULL))`, j.ID, j.User).Scan(&valid)
	if err != nil {
		return err
	}
	if valid != len(j.Plan) {
		return errors.New("notebookCopyIncomplete")
	}
	result, err := p.db.Exec(`UPDATE shared_notebook_copy_jobs SET complete=true,updated_at=now() WHERE id=$1 AND user_id=$2 AND next_index=$3 AND copied_notes=total_notes AND NOT cancel_requested`, j.ID, j.User, len(j.Plan))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("notebookCopyCancelled")
	}
	return nil
}

func RequestNotebookCopyCancel(user, id string) error {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return errors.New("saveFailed")
	}
	updated, err := p.db.Exec(`UPDATE shared_notebook_copy_jobs SET cancel_requested=CASE WHEN complete THEN cancel_requested ELSE true END,updated_at=now() WHERE id=$1 AND user_id=$2`, id, user)
	if err != nil {
		return err
	}
	if n, _ := updated.RowsAffected(); n > 0 {
		return nil
	}
	// Tombstones also cover cancellation arriving before the first batch creates
	// its plan. That late batch cannot insert or publish any destination records.
	_, err = p.db.Exec(`INSERT INTO shared_notebook_copy_jobs(id,user_id,request_json,plan_json,root_id,family_id,total_notes,cancel_requested,cancelled)
 VALUES($1,$2,'{}','[]','000000000000000000000000','000000000000000000000000',0,true,true)
 ON CONFLICT(id) DO UPDATE SET cancel_requested=CASE WHEN shared_notebook_copy_jobs.complete THEN shared_notebook_copy_jobs.cancel_requested ELSE true END,updated_at=now() WHERE shared_notebook_copy_jobs.user_id=$2`, id, user)
	return err
}
func NotebookCopyCancelRequested(user, id string) (bool, error) {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return false, errors.New("saveFailed")
	}
	var requested bool
	err := p.db.QueryRow(`SELECT cancel_requested FROM shared_notebook_copy_jobs WHERE id=$1 AND user_id=$2`, id, user).Scan(&requested)
	return requested, err
}
func MarkNotebookCopyCancelled(user, id string) error {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return errors.New("saveFailed")
	}
	_, err := p.db.Exec(`UPDATE shared_notebook_copy_jobs SET cancelled=true,updated_at=now() WHERE id=$1 AND user_id=$2 AND cancel_requested AND NOT complete`, id, user)
	return err
}
func ResumeNotebookCopyJob(user, id string) error {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return errors.New("saveFailed")
	}
	result, err := p.db.Exec(`UPDATE shared_notebook_copy_jobs SET cancel_requested=false,cancelled=false,updated_at=now() WHERE id=$1 AND user_id=$2 AND (cancelled OR NOT cancel_requested) AND NOT complete`, id, user)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return errors.New("notebookCopyBusy")
	}
	return nil
}

// An interrupted new-note write can leave a metadata row without a body.
// Only the preallocated, provenance-bound destination of this job is repaired.
func RepairIncompleteSharedCopy(user, target string) bool {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return false
	}
	tx, err := p.db.Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`DELETE FROM note_images WHERE note_id IN (SELECT id FROM notes WHERE id=$1 AND user_id=$2 AND NOT EXISTS(SELECT 1 FROM note_contents WHERE id=$1))`, target, user); err != nil {
		return false
	}
	if _, err = tx.Exec(`DELETE FROM notes WHERE id=$1 AND user_id=$2 AND NOT EXISTS(SELECT 1 FROM note_contents WHERE id=$1)`, target, user); err != nil {
		return false
	}
	return tx.Commit() == nil
}
