package ai

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"math"
	"reflect"
	"time"

	"github.com/gemsnote/gemsnote/internal/notefiles"
	"github.com/lib/pq"
	"gopkg.in/mgo.v2/bson"
)

const TransferSchema = `ALTER TABLE ai_runs ADD COLUMN IF NOT EXISTS result_note_id TEXT NOT NULL DEFAULT '';
ALTER TABLE ai_runs ADD COLUMN IF NOT EXISTS write_note_id TEXT NOT NULL DEFAULT '';
UPDATE ai_runs SET result_note_id=COALESCE(proposal#>>'{transfer,resultNoteId}',note_id::text)
 WHERE result_note_id='' AND status='completed' AND proposal_status='approved';
UPDATE ai_runs SET write_note_id=COALESCE(proposal#>>'{transfer,source,noteId}',note_id::text)
 WHERE write_note_id='' AND status='awaiting_approval';
CREATE UNIQUE INDEX IF NOT EXISTS idx_ai_runs_pending_write_note ON ai_runs(user_id,write_note_id)
 WHERE status='awaiting_approval' AND write_note_id<>'';` + CopyFileSchema

const (
	MaxTransferAttachments     = 100
	MaxTransferAttachmentBytes = notefiles.MaxCopyFileBytes
	MaxTransferTotalBytes      = int64(64 * 1024 * 1024)
)

// TransferSource describes the approved version without returning a second
// full body or a filesystem path in the proposal. Digests are never tools.
type TransferSource struct {
	NoteID         string   `json:"noteId"`
	NotebookID     string   `json:"notebookId"`
	Title          string   `json:"title"`
	Tags           []string `json:"tags"`
	USN            int      `json:"usn"`
	Markdown       bool     `json:"markdown"`
	ContentDigest  string   `json:"contentDigest"`
	MetadataDigest string   `json:"metadataDigest"`
}

type TransferNotebook struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	ParentID string `json:"parentId"`
	USN      int    `json:"usn"`
}

type TransferAttachment struct {
	ID       string `json:"id"`
	ResultID string `json:"resultId"`
	Title    string `json:"title"`
	Size     int64  `json:"size"`
	Type     string `json:"type"`
}

type TransferProposal struct {
	Operation         string               `json:"operation"`
	Source            TransferSource       `json:"source"`
	SourceNotebook    *TransferNotebook    `json:"sourceNotebook"`
	TargetNotebook    TransferNotebook     `json:"targetNotebook"`
	ResultNoteID      string               `json:"resultNoteId"`
	Attachments       []TransferAttachment `json:"attachments"`
	AttachmentsDigest string               `json:"attachmentsDigest"`
	TotalBytes        int64                `json:"totalBytes"`
	Access            TransferAccess       `json:"access"`
}

func ContentDigest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func scopeContains(scope Scope, id string) bool {
	for _, allowed := range scope.NotebookIDs {
		if id == allowed {
			return true
		}
	}
	return false
}

func transferSource(ctx context.Context, tx *sql.Tx, owner, id string) (TransferSource, NoteSnapshot, error) {
	var source TransferSource
	var snapshot NoteSnapshot
	var metadata struct {
		Description, Src, Cover string
		Star                    bool
		Created, Updated        time.Time
	}
	err := tx.QueryRowContext(ctx, `SELECT n.id,n.notebook_id,n.title,n.tags,n.usn,n.is_markdown,c.content,n.description,n.src,n.img_src,n.is_star,n.created_time,n.updated_time FROM notes n JOIN note_contents c ON c.id=n.id AND c.user_id=n.user_id WHERE n.id=$1 AND n.user_id=$2 AND NOT n.is_deleted AND NOT n.is_trash AND octet_length(c.content)<=1048576 AND octet_length(n.title)<=1000 AND octet_length(n.description)+octet_length(n.src)+octet_length(n.img_src)<=1048576 FOR UPDATE OF n,c`, id, owner).Scan(&snapshot.NoteID, &snapshot.NotebookID, &snapshot.Title, pq.Array(&snapshot.Tags), &snapshot.USN, &snapshot.Markdown, &snapshot.Content, &metadata.Description, &metadata.Src, &metadata.Cover, &metadata.Star, &metadata.Created, &metadata.Updated)
	if err == sql.ErrNoRows {
		return source, snapshot, ErrTaskNotFound
	}
	if err != nil {
		return source, snapshot, err
	}
	if len(snapshot.Tags) > 100 {
		return source, snapshot, ErrTaskLimit
	}
	for _, tag := range snapshot.Tags {
		if len(tag) > 100 {
			return source, snapshot, ErrTaskLimit
		}
	}
	if snapshot.Tags == nil {
		snapshot.Tags = []string{}
	}
	metadata.Created = metadata.Created.UTC()
	metadata.Updated = metadata.Updated.UTC()
	source = TransferSource{NoteID: snapshot.NoteID, NotebookID: snapshot.NotebookID, Title: snapshot.Title, Tags: snapshot.Tags, USN: snapshot.USN, Markdown: snapshot.Markdown, ContentDigest: ContentDigest(snapshot.Content), MetadataDigest: digest(metadata)}
	return source, snapshot, nil
}

func transferNotebook(ctx context.Context, tx *sql.Tx, owner, id string) (*TransferNotebook, error) {
	var book TransferNotebook
	err := tx.QueryRowContext(ctx, `SELECT id,title,COALESCE(parent_notebook_id::text,''),usn FROM notebooks WHERE id=$1 AND user_id=$2 AND NOT is_deleted AND NOT is_trash FOR SHARE`, id, owner).Scan(&book.ID, &book.Title, &book.ParentID, &book.USN)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(book.Title) > 1000 {
		return nil, ErrTaskLimit
	}
	return &book, nil
}

// The canonical manifest includes internal file metadata, but only its digest
// and the public attachment descriptors leave this package.
func transferAttachments(ctx context.Context, tx *sql.Tx, noteID, operation string) ([]TransferAttachment, string, int64, error) {
	type record struct {
		ID, Owner, Name, Title, Type, Path string
		Size                               int64
		Created                            time.Time
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,upload_user_id,name,title,type,path,size,created_time FROM attachs WHERE note_id=$1 ORDER BY id LIMIT 101 FOR SHARE`, noteID)
	if err != nil {
		return nil, "", 0, err
	}
	defer rows.Close()
	manifest := []record{}
	attachments := []TransferAttachment{}
	var total int64
	for rows.Next() {
		var a record
		if err = rows.Scan(&a.ID, &a.Owner, &a.Name, &a.Title, &a.Type, &a.Path, &a.Size, &a.Created); err != nil {
			return nil, "", 0, err
		}
		if len(manifest) == MaxTransferAttachments || a.Size < 0 || a.Size > math.MaxInt64-total || len(a.Name) > 4096 || len(a.Title) > 4096 || len(a.Path) > 4096 || len(a.Type) > 255 {
			return nil, "", 0, ErrTaskLimit
		}
		total += a.Size
		if operation == "copy" && (a.Size > MaxTransferAttachmentBytes || total > MaxTransferTotalBytes) {
			return nil, "", 0, ErrTaskLimit
		}
		a.Created = a.Created.UTC()
		manifest = append(manifest, a)
		attachments = append(attachments, TransferAttachment{ID: a.ID, ResultID: a.ID, Title: a.Title, Size: a.Size, Type: a.Type})
	}
	if err = rows.Err(); err != nil {
		return nil, "", 0, err
	}
	return attachments, digest(manifest), total, nil
}

// PlanTransfer creates no note, file, or history. Callers must persist the
// returned proposal and get explicit approval before using a business writer.
// The model receives this tool only with explicit per-session transfer scope.
func (s Tasks) PlanTransfer(ctx context.Context, w Work, operation, sourceID, targetID string) (Proposal, error) {
	if sourceID == "" {
		sourceID = w.Run.NoteID
	}
	if (operation != "copy" && operation != "move") || !validIDs(sourceID, targetID) {
		return Proposal{}, ErrTask
	}
	tx, scope, err := s.contextTx(ctx, w)
	if err != nil {
		return Proposal{}, err
	}
	defer tx.Rollback()
	if !scope.AllowTransfers || !scopeContains(scope, targetID) {
		return Proposal{}, ErrTaskNotFound
	}
	var pending bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ai_runs WHERE user_id=$1 AND (note_id=$2 OR write_note_id=$2) AND status='awaiting_approval')`, w.Owner, sourceID).Scan(&pending); err != nil {
		return Proposal{}, err
	}
	if pending {
		return Proposal{}, ErrTaskConflict
	}
	source, snapshot, err := transferSource(ctx, tx, w.Owner, sourceID)
	if err != nil {
		return Proposal{}, err
	}
	if sourceID != w.Run.NoteID {
		if !scopeContains(scope, source.NotebookID) {
			return Proposal{}, ErrTaskNotFound
		}
		if err = s.recordContext(ctx, tx, w, []ContextNote{{NoteID: sourceID, USN: source.USN}}); err != nil {
			return Proposal{}, err
		}
	} else if err = compareTransferAnchor(ctx, tx, w.Owner, w.Run, snapshot); err != nil {
		return Proposal{}, err
	}
	if operation == "move" && source.NotebookID == targetID {
		return Proposal{}, ErrTransferNoop
	}
	from, err := transferNotebook(ctx, tx, w.Owner, source.NotebookID)
	if err != nil {
		return Proposal{}, err
	}
	target, err := transferNotebook(ctx, tx, w.Owner, targetID)
	if err != nil {
		return Proposal{}, err
	}
	if target == nil {
		return Proposal{}, ErrTaskNotFound
	}
	attachments, hash, total, err := transferAttachments(ctx, tx, sourceID, operation)
	if err != nil {
		return Proposal{}, err
	}
	resultID := sourceID
	if operation == "copy" {
		resultID = bson.NewObjectId().Hex()
		for i := range attachments {
			attachments[i].ResultID = bson.NewObjectId().Hex()
		}
	}
	proposal := Proposal{Tags: []string{}, Transfer: &TransferProposal{Operation: operation, Source: source, SourceNotebook: from, TargetNotebook: *target, ResultNoteID: resultID, Attachments: attachments, AttachmentsDigest: hash, TotalBytes: total}}
	if proposal.Transfer.Access, err = transferAccess(ctx, tx, w.Owner, *proposal.Transfer); err != nil {
		return Proposal{}, err
	}
	return proposal, tx.Commit()
}

// Read the anchor from SQL instead of trusting a caller-supplied Work snapshot.
func compareTransferAnchor(ctx context.Context, tx *sql.Tx, owner string, run Run, current NoteSnapshot) error {
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT snapshot FROM ai_runs WHERE id=$1 AND user_id=$2 AND session_id=$3 AND note_id=$4`, run.ID, owner, run.SessionID, current.NoteID).Scan(&raw)
	if err == sql.ErrNoRows {
		return ErrTaskNotFound
	}
	if err != nil {
		return err
	}
	var expected NoteSnapshot
	if json.Unmarshal(raw, &expected) != nil {
		return ErrTask
	}
	if expected.USN != current.USN || expected.Title != current.Title || expected.Content != current.Content || expected.Markdown != current.Markdown || expected.NotebookID != current.NotebookID || !reflect.DeepEqual(emptyTags(expected.Tags), current.Tags) {
		return ErrNoteChanged
	}
	return nil
}

func emptyTags(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}

// ValidateTransferSource is shared by the transactional business writers. The
// caller must hold the account operation lock and use its approval transaction.
func ValidateTransferSource(ctx context.Context, tx *sql.Tx, owner string, expected TransferSource) (NoteSnapshot, error) {
	if !validIDs(owner, expected.NoteID) {
		return NoteSnapshot{}, ErrTask
	}
	actual, snapshot, err := transferSource(ctx, tx, owner, expected.NoteID)
	if err != nil {
		return NoteSnapshot{}, err
	}
	if !reflect.DeepEqual(actual, expected) {
		return NoteSnapshot{}, ErrNoteChanged
	}
	return snapshot, nil
}

// ValidateTransferManifest can be repeated after filesystem preparation to
// detect a newly inserted attachment as well as changes to existing records.
func ValidateTransferManifest(ctx context.Context, tx *sql.Tx, p TransferProposal) error {
	if !validIDs(p.Source.NoteID) || (p.Operation != "copy" && p.Operation != "move") || len(p.Attachments) > MaxTransferAttachments {
		return ErrTask
	}
	attachments, hash, total, err := transferAttachments(ctx, tx, p.Source.NoteID, p.Operation)
	if err != nil {
		return err
	}
	if hash != p.AttachmentsDigest || total != p.TotalBytes || len(attachments) != len(p.Attachments) {
		return ErrNoteChanged
	}
	ids := map[string]bool{}
	for i, actual := range attachments {
		planned := p.Attachments[i]
		if !validIDs(planned.ResultID) || ids[planned.ResultID] || (p.Operation == "move" && planned.ResultID != actual.ID) || (p.Operation == "copy" && planned.ResultID == actual.ID) {
			return ErrTask
		}
		ids[planned.ResultID] = true
		actual.ResultID = planned.ResultID
		if actual != planned {
			return ErrNoteChanged
		}
	}
	return nil
}

// validateTransfer holds resource locks through the caller's commit. Approval
// checks the persisted plan again even if a custom writer omits those checks.
func validateTransfer(ctx context.Context, tx *sql.Tx, owner string, run Run, scope Scope, p TransferProposal) error {
	if !scope.AllowTransfers || !scopeContains(scope, p.TargetNotebook.ID) {
		return ErrTaskNotFound
	}
	if (p.Operation != "copy" && p.Operation != "move") || !validIDs(p.Source.NoteID, p.TargetNotebook.ID, p.ResultNoteID) || (p.Operation == "copy" && p.ResultNoteID == p.Source.NoteID) || (p.Operation == "move" && (p.ResultNoteID != p.Source.NoteID || p.Source.NotebookID == p.TargetNotebook.ID)) {
		return ErrTask
	}
	source, snapshot, err := transferSource(ctx, tx, owner, p.Source.NoteID)
	if err != nil {
		return err
	}
	if p.Source.NoteID != run.NoteID {
		if !scopeContains(scope, source.NotebookID) {
			return ErrTaskNotFound
		}
		var pinned bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ai_context_references WHERE run_id=$1 AND session_id=$2 AND note_id=$3 AND usn=$4)`, run.ID, run.SessionID, source.NoteID, source.USN).Scan(&pinned); err != nil {
			return err
		}
		if !pinned {
			return ErrNoteChanged
		}
	} else if err = compareTransferAnchor(ctx, tx, owner, run, snapshot); err != nil {
		return err
	}
	if !reflect.DeepEqual(source, p.Source) {
		return ErrNoteChanged
	}
	from, err := transferNotebook(ctx, tx, owner, source.NotebookID)
	if err != nil {
		return err
	}
	target, err := transferNotebook(ctx, tx, owner, p.TargetNotebook.ID)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(from, p.SourceNotebook) || target == nil || *target != p.TargetNotebook {
		return ErrNoteChanged
	}
	access, err := transferAccess(ctx, tx, owner, p)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(access, p.Access) {
		return ErrSharingChanged
	}
	if err = ValidateTransferManifest(ctx, tx, p); err != nil {
		return err
	}
	if p.Operation == "copy" {
		var collision bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM notes WHERE id=$1) OR EXISTS(SELECT 1 FROM attachs WHERE id=ANY($2))`, p.ResultNoteID, pq.Array(transferResultIDs(p.Attachments))).Scan(&collision); err != nil {
			return err
		}
		if collision {
			return ErrTaskConflict
		}
	}
	return nil
}

func transferResultIDs(attachments []TransferAttachment) []string {
	ids := []string{}
	for _, a := range attachments {
		ids = append(ids, a.ResultID)
	}
	return ids
}
