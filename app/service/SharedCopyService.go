package service

import (
	"errors"
	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/internal/notefiles"
	"gopkg.in/mgo.v2/bson"
)

func (s *ShareService) CopyReceivedNote(user, owner, source, destination, mode, target, root string, expected int, receipts ...db.NotebookCopyReceipt) (info.Note, error) {
	fail := func(code string) (info.Note, error) { return info.Note{}, errors.New(code) }
	if !bson.IsObjectIdHex(user) || !bson.IsObjectIdHex(owner) || !bson.IsObjectIdHex(source) || !bson.IsObjectIdHex(destination) || user == owner {
		return fail("invalidRequest")
	}
	if !s.HasReadPerm(owner, user, source) {
		return fail("noAuth")
	}
	book := notebookService.GetNotebook(destination, user)
	if book.NotebookId == "" || book.IsTrash || book.IsDeleted {
		return fail("invalidNotebook")
	}
	if mode != "" && mode != "new" && mode != "update" {
		return fail("invalidRequest")
	}
	unlock, err := db.LockSharedCopy(user, owner, source, "note")
	if err != nil {
		return fail("saveFailed")
	}
	defer unlock()
	copies, err := db.SharedCopyTargets(user, owner, source, "note", root)
	if err != nil {
		return fail("saveFailed")
	}
	if mode == "" && len(copies) > 0 {
		return fail("sharedCopyExists")
	}
	if mode != "update" {
		id := bson.NewObjectId().Hex()
		if len(receipts) > 0 {
			id = receipts[0].TargetID
			if !bson.IsObjectIdHex(id) {
				return fail("invalidRequest")
			}
			if prior := noteService.GetNote(id, user); prior.NoteId != "" {
				bound := false
				for _, copy := range copies {
					if copy.ID == id {
						bound = true
					}
				}
				if !bound {
					return fail("conflict")
				}
				if body := noteService.GetNoteContent(id, user); body.NoteId != "" {
					if db.AdvanceNotebookCopyJob(user, receipts[0], true) != nil {
						return fail("saveFailed")
					}
					return prior, nil
				}
				if !db.RepairIncompleteSharedCopy(user, id) {
					return fail("saveFailed")
				}
			}
			if !db.DeleteAll(db.Attachs, bson.M{"NoteId": bson.ObjectIdHex(id), "UploadUserId": bson.ObjectIdHex(user)}) {
				return fail("saveFailed")
			}
		}
		if err = db.RecordSharedCopy(user, owner, source, "note", id, root); err != nil {
			return fail("saveFailed")
		}
		var copied info.Note
		if len(receipts) > 0 {
			copied = noteService.CopySharedNoteVersion(source, destination, owner, user, id, receipts[0].SourceUSN)
		} else {
			copied = noteService.CopySharedNote(source, destination, owner, user, id)
		}
		if copied.NoteId == "" {
			return fail("saveFailed")
		}
		if len(receipts) > 0 {
			if db.AdvanceNotebookCopyJob(user, receipts[0], true) != nil {
				return fail("saveFailed")
			}
		}
		return copied, nil
	}
	found := false
	for _, copy := range copies {
		if copy.ID == target {
			found = true
		}
	}
	if !found {
		return fail("noAuth")
	}
	old := noteService.GetNote(target, user)
	if old.NoteId == "" || old.IsTrash || old.IsDeleted || old.Usn != expected {
		return fail("conflict")
	}
	original := noteService.GetNote(source, owner)
	if len(receipts) > 0 && original.Usn != receipts[0].SourceUSN {
		return fail("notebookCopySourceChanged")
	}
	body := noteService.GetNoteContent(source, owner)
	if original.NoteId == "" || body.NoteId == "" {
		return fail("notExists")
	}
	original.IsPrivate = noteService.AIPrivate(original)
	stage := bson.NewObjectId().Hex()
	defer db.DeleteAll(db.Attachs, bson.M{"NoteId": bson.ObjectIdHex(stage), "UploadUserId": bson.ObjectIdHex(user)})
	content := noteImageService.CopyNoteImages(source, owner, target, body.Content, user)
	attachmentIDs := map[string]string{}
	if !attachService.CopyAttachs(source, stage, user, func(before, after string) { attachmentIDs[before] = after }) {
		return fail("saveFailed")
	}
	content = notefiles.RewriteAttachmentLinks(content, attachmentIDs)
	if latest := noteService.GetNote(source, owner); latest.Usn != original.Usn || !s.HasReadPerm(owner, user, source) {
		return fail("conflict")
	}
	HistoryMutationMutex.Lock()
	defer HistoryMutationMutex.Unlock()
	history, ok := noteContentHistoryService.CurrentSnapshot(target, user)
	if !ok {
		return fail("historySaveFailed")
	}
	if err = db.UpdateSharedCopy(user, target, stage, expected, original, content, history, receipts...); err != nil {
		if err.Error() == "conflict" {
			return fail("conflict")
		}
		return fail("saveFailed")
	}
	for _, tag := range original.Tags {
		tagService.AddOrUpdateTag(user, tag)
	}
	return noteService.GetNote(target, user), nil
}
