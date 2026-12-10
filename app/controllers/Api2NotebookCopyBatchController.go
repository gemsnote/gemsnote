package controllers

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
	"time"
)

func (c Api2) copySharedNotebookBatch(p notebookCopyRequest) revel.Result {
	if !bson.IsObjectIdHex(p.CopyID) || p.BatchSize != 100 {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	user := c.GetUserId()
	unlock, err := db.LockSharedCopy(user, p.OwnerID, p.NotebookID, "notebook", p.CopyID)
	if err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "notebookCopyBusy"})
	}
	defer unlock()
	raw, _ := json.Marshal(p)
	job, err := db.GetNotebookCopyJob(user, p.CopyID)
	if err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "saveFailed"})
	}
	if job != nil {
		if job.CancelRequested && !job.Complete {
			return c.stopNotebookCopy(job)
		}
		var stored notebookCopyRequest
		if json.Unmarshal(job.Request, &stored) != nil || stored != p {
			return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
		}
	} else {
		job, err = c.planNotebookCopy(p, raw)
		if err != nil {
			return c.RenderJSON(info.Re{Ok: false, Msg: err.Error()})
		}
		if err = db.CreateNotebookCopyJob(job); err != nil {
			if stopped, _ := db.GetNotebookCopyJob(user, p.CopyID); stopped != nil && stopped.CancelRequested {
				return c.stopNotebookCopy(stopped)
			}
			return c.RenderJSON(info.Re{Ok: false, Msg: "saveFailed"})
		}
	}
	result := func(msg string) revel.Result {
		return c.notebookCopyResult(job, msg)
	}
	if job.Complete {
		return result("")
	}
	processed := 0
	started := time.Now()
	for job.Next < len(job.Plan) {
		requested, err := db.NotebookCopyCancelRequested(user, job.ID)
		if err != nil {
			return result("saveFailed")
		}
		if requested {
			return c.stopNotebookCopy(job)
		}
		// At most 100 notes, and yield between items after 15 seconds when media is slow.
		if processed >= 100 || time.Since(started) > 15*time.Second {
			break
		}
		step := job.Plan[job.Next]
		receipt := db.NotebookCopyReceipt{JobID: job.ID, Index: job.Next, TargetID: step.Target, SourceUSN: step.SourceUSN}
		if step.Kind == "notebook" {
			source := notebookService.GetNotebook(step.Source, p.OwnerID)
			if !shareService.HasReadNotebookPerm(p.OwnerID, user, step.Source) {
				return result("noAuth")
			}
			published := !step.Update && notebookService.GetNotebook(step.Target, user).NotebookId != ""
			if source.NotebookId == "" || !published && source.Usn != step.SourceUSN {
				return result("notebookCopySourceChanged")
			}
			if step.Update {
				err = db.UpdateNotebookCopyStep(user, step, receipt)
			} else {
				if err = db.RecordSharedCopy(user, p.OwnerID, step.Source, "notebook", step.Target, job.Family); err == nil {
					book := info.Notebook{NotebookId: bson.ObjectIdHex(step.Target), UserId: bson.ObjectIdHex(user), Title: step.Title, IsPrivate: step.Private}
					if step.Parent != "" {
						book.ParentNotebookId = bson.ObjectIdHex(step.Parent)
					}
					if ok, _, _ := notebookService.AddNotebookIdempotent(book); !ok {
						err = errors.New("saveFailed")
					} else {
						err = db.AdvanceNotebookCopyJob(user, receipt, false)
					}
				}
			}
		} else {
			source := noteService.GetNote(step.Source, p.OwnerID)
			if !shareService.HasReadPerm(p.OwnerID, user, step.Source) {
				return result("noAuth")
			}
			published := !step.Update && noteService.GetNote(step.Target, user).NoteId != "" && noteService.GetNoteContent(step.Target, user).NoteId != ""
			if source.NoteId == "" || !published && source.Usn != step.SourceUSN {
				return result("notebookCopySourceChanged")
			}
			mode := "new"
			if step.Update {
				mode = "update"
			}
			_, err = shareService.CopyReceivedNote(user, p.OwnerID, step.Source, step.Parent, mode, step.Target, job.Family, step.TargetUSN, receipt)
			if err == nil {
				job.Copied++
				processed++
			}
		}
		if err != nil {
			return result(err.Error())
		}
		job.Next++
	}
	requested, err := db.NotebookCopyCancelRequested(user, job.ID)
	if err != nil {
		return result("saveFailed")
	}
	if requested {
		return c.stopNotebookCopy(job)
	}
	if job.Next == len(job.Plan) {
		if err = db.FinishNotebookCopyJob(job); err != nil {
			if requested, _ := db.NotebookCopyCancelRequested(user, job.ID); requested {
				return c.stopNotebookCopy(job)
			}
			return result("notebookCopyIncomplete")
		}
		job.Complete = true
	}
	return result("")
}

func (c Api2) notebookCopyResult(job *db.NotebookCopyJob, msg string) revel.Result {
	return c.RenderJSON(map[string]interface{}{"Ok": msg == "", "Msg": msg, "CopyId": job.ID, "NotebookId": job.Root, "CopiedNotes": job.Copied, "TotalNotes": job.Total, "Complete": job.Complete, "CancelRequested": job.CancelRequested, "Cancelled": job.Cancelled})
}
func (c Api2) stopNotebookCopy(job *db.NotebookCopyJob) revel.Result {
	if err := db.MarkNotebookCopyCancelled(job.User, job.ID); err != nil {
		return c.notebookCopyResult(job, "saveFailed")
	}
	fresh, err := db.GetNotebookCopyJob(job.User, job.ID)
	if err != nil || fresh == nil {
		return c.notebookCopyResult(job, "saveFailed")
	}
	return c.notebookCopyResult(fresh, "")
}

func (c Api2) CancelNotebookCopy() revel.Result {
	var p struct {
		CopyID string `json:"copyId"`
	}
	if c.body(&p) != nil || !bson.IsObjectIdHex(p.CopyID) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	user := c.GetUserId()
	if err := db.RequestNotebookCopyCancel(user, p.CopyID); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "saveFailed"})
	}
	job, err := db.GetNotebookCopyJob(user, p.CopyID)
	if err != nil || job == nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "notExists"})
	}
	if !job.Complete && !job.Cancelled {
		var source notebookCopyRequest
		if json.Unmarshal(job.Request, &source) != nil {
			return c.notebookCopyResult(job, "saveFailed")
		}
		unlock, acquired, err := db.TryLockSharedCopy(user, "", job.ID, "notebook-job")
		if err != nil {
			return c.notebookCopyResult(job, "saveFailed")
		}
		if acquired {
			defer unlock()
			return c.stopNotebookCopy(job)
		}
	}
	return c.notebookCopyResult(job, "")
}

func (c Api2) ResumeNotebookCopy() revel.Result {
	var p struct {
		CopyID string `json:"copyId"`
	}
	if c.body(&p) != nil || !bson.IsObjectIdHex(p.CopyID) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	user := c.GetUserId()
	job, err := db.GetNotebookCopyJob(user, p.CopyID)
	if err != nil || job == nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "notExists"})
	}
	if job.Complete {
		return c.notebookCopyResult(job, "")
	}
	if len(job.Plan) == 0 {
		return c.RenderJSON(map[string]interface{}{"Ok": true, "RestartRequired": true})
	}
	var source notebookCopyRequest
	if json.Unmarshal(job.Request, &source) != nil {
		return c.notebookCopyResult(job, "saveFailed")
	}
	unlock, acquired, err := db.TryLockSharedCopy(user, "", job.ID, "notebook-job")
	if err != nil {
		return c.notebookCopyResult(job, "saveFailed")
	}
	if !acquired {
		return c.notebookCopyResult(job, "notebookCopyBusy")
	}
	defer unlock()
	if err = db.ResumeNotebookCopyJob(user, p.CopyID); err != nil {
		return c.notebookCopyResult(job, err.Error())
	}
	job.CancelRequested = false
	job.Cancelled = false
	return c.notebookCopyResult(job, "")
}

func (c Api2) planNotebookCopy(p notebookCopyRequest, raw []byte) (*db.NotebookCopyJob, error) {
	fail := func(code string) (*db.NotebookCopyJob, error) { return nil, errors.New(code) }
	user := c.GetUserId()
	if p.ParentID != "" {
		book := notebookService.GetNotebook(p.ParentID, user)
		if book.NotebookId == "" || book.IsTrash || book.IsDeleted {
			return fail("invalidNotebook")
		}
	}
	prior, err := db.SharedCopyTargets(user, p.OwnerID, p.NotebookID, "notebook", "")
	if err != nil {
		return fail("saveFailed")
	}
	if p.Mode == "" && len(prior) > 0 {
		return fail("sharedCopyExists")
	}
	job := &db.NotebookCopyJob{ID: p.CopyID, User: user, Request: bytes.Clone(raw), Plan: []db.NotebookCopyStep{}}
	if p.Mode == "update" {
		valid := false
		for _, copy := range prior {
			if copy.ID == p.TargetID && copy.USN == p.USN {
				valid = true
			}
		}
		if !valid {
			return fail("conflict")
		}
		job.Root = p.TargetID
		job.Family, err = db.SharedCopyFamily(user, p.TargetID, "notebook")
		if err != nil {
			return fail("saveFailed")
		}
	} else {
		job.Root = bson.NewObjectId().Hex()
		job.Family = job.Root
	}
	books, notes, err := db.NotebookCopySnapshot(p.OwnerID, p.NotebookID, p.IncludeChildren)
	if err != nil {
		return fail("saveFailed")
	}
	if len(books) == 0 {
		return fail("notExists")
	}
	byBook := map[string][]info.Note{}
	for _, note := range notes {
		byBook[note.NotebookId.Hex()] = append(byBook[note.NotebookId.Hex()], note)
	}
	targets := map[string]string{}
	for _, book := range books {
		if !shareService.HasReadNotebookPerm(p.OwnerID, user, book.NotebookId.Hex()) {
			continue
		}
		if book.NotebookId == "" {
			return fail("notExists")
		}
		id := book.NotebookId.Hex()
		target, parent := bson.NewObjectId().Hex(), p.ParentID
		if id == p.NotebookID {
			target = job.Root
		} else if mapped := targets[book.ParentNotebookId.Hex()]; mapped != "" {
			parent = mapped
		}
		step := db.NotebookCopyStep{Kind: "notebook", Source: id, Target: target, Parent: parent, Title: book.Title, SourceUSN: book.Usn, Private: book.IsPrivate}
		if p.Mode == "update" {
			matches, err := db.SharedCopyTargets(user, p.OwnerID, id, "notebook", job.Family)
			if err != nil {
				return fail("saveFailed")
			}
			for _, copy := range matches {
				if id != p.NotebookID || copy.ID == job.Root {
					step.Target = copy.ID
					step.TargetUSN = copy.USN
					step.Update = true
					break
				}
			}
			if id == p.NotebookID && !step.Update {
				return fail("conflict")
			}
		}
		targets[id] = step.Target
		job.Plan = append(job.Plan, step)
		for _, note := range byBook[id] {
			step := db.NotebookCopyStep{Kind: "note", Source: note.NoteId.Hex(), SourceUSN: note.Usn, Target: bson.NewObjectId().Hex(), Parent: targets[id]}
			if p.Mode == "update" {
				copies, err := db.SharedCopyTargets(user, p.OwnerID, step.Source, "note", job.Family)
				if err != nil {
					return fail("saveFailed")
				}
				if len(copies) > 0 {
					step.Target = copies[0].ID
					step.TargetUSN = copies[0].USN
					step.Update = true
				}
			}
			job.Plan = append(job.Plan, step)
			job.Total++
		}
	}
	return job, nil
}
