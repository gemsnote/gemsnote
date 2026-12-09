package ai

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/lib/pq"
	"gopkg.in/mgo.v2/bson"
)

const TaskSchema = `CREATE TABLE IF NOT EXISTS ai_sessions (
 id CHAR(24) PRIMARY KEY,user_id CHAR(24) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 note_id CHAR(24) NOT NULL,profile_id CHAR(24) NOT NULL,profile_version BIGINT NOT NULL,
 deleted_at TIMESTAMPTZ,created_at TIMESTAMPTZ NOT NULL DEFAULT now());
 CREATE INDEX IF NOT EXISTS idx_ai_sessions_user ON ai_sessions(user_id,created_at);
 CREATE TABLE IF NOT EXISTS ai_runs (
 id CHAR(24) PRIMARY KEY,user_id CHAR(24) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 session_id CHAR(24) NOT NULL REFERENCES ai_sessions(id),note_id CHAR(24) NOT NULL,
 request_id VARCHAR(100) NOT NULL,request_digest TEXT NOT NULL,expected_usn INTEGER NOT NULL,
 message TEXT NOT NULL,include_content BOOLEAN NOT NULL,status TEXT NOT NULL,
 error_code TEXT NOT NULL DEFAULT '',answer TEXT NOT NULL DEFAULT '',snapshot JSONB NOT NULL,
 proposal JSONB,proposal_digest TEXT NOT NULL DEFAULT '',proposal_status TEXT NOT NULL DEFAULT '',proposal_expires TIMESTAMPTZ,
 result_usn INTEGER NOT NULL DEFAULT 0,input_tokens INTEGER NOT NULL DEFAULT 0,output_tokens INTEGER NOT NULL DEFAULT 0,
 lease_token TEXT NOT NULL DEFAULT '',lease_until TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 UNIQUE(user_id,request_id),CHECK(status IN ('queued','running','awaiting_approval','completed','failed','cancelled')));
 CREATE UNIQUE INDEX IF NOT EXISTS idx_ai_runs_active_session ON ai_runs(session_id) WHERE status IN ('queued','running','awaiting_approval');
 CREATE UNIQUE INDEX IF NOT EXISTS idx_ai_runs_pending_note ON ai_runs(user_id,note_id) WHERE status='awaiting_approval';
 CREATE INDEX IF NOT EXISTS idx_ai_runs_queue ON ai_runs(created_at) WHERE status='queued';` + EventCleanupSchema + ScopeSchema + TransferSchema + AccessSchema + HandoffSchema + ClientSessionSchema

var (
	ErrHandoffContent = errors.New("aiHandoffContentRequired")
	ErrTask           = errors.New("aiInvalidTask")
	ErrTaskConflict   = errors.New("aiTaskConflict")
	ErrTaskLimit      = errors.New("aiTaskLimit")
	ErrNoteChanged    = errors.New("aiNoteChanged")
	ErrTaskNotFound   = errors.New("aiTaskNotFound")
)

type NoteSnapshot struct {
	NoteID     string   `json:"noteId"`
	NotebookID string   `json:"notebookId,omitempty"`
	Title      string   `json:"title"`
	Content    string   `json:"content"`
	Tags       []string `json:"tags"`
	USN        int      `json:"usn"`
	Markdown   bool     `json:"markdown"`
}

type Session struct {
	ID             string       `json:"id"`
	NoteID         string       `json:"noteId"`
	ProfileID      string       `json:"profileId"`
	ProfileVersion int64        `json:"profileVersion"`
	CreatedAt      time.Time    `json:"createdAt"`
	Scope          Scope        `json:"scope"`
	ActiveRunID    string       `json:"activeRunId"`
	Handoff        *HandoffInfo `json:"handoff,omitempty"`
}

type Proposal struct {
	Title           string            `json:"title"`
	Content         string            `json:"content"`
	Tags            []string          `json:"tags"`
	Transfer        *TransferProposal `json:"transfer,omitempty"`
	RichTextEdits   []RichTextEdit    `json:"richTextEdits,omitempty"`
	RichTextChanges []RichTextChange  `json:"richTextChanges,omitempty"`
}

type Run struct {
	ID              string       `json:"id"`
	SessionID       string       `json:"sessionId"`
	NoteID          string       `json:"noteId"`
	Status          string       `json:"status"`
	Error           string       `json:"error"`
	Answer          string       `json:"answer"`
	Message         string       `json:"message"`
	Snapshot        NoteSnapshot `json:"snapshot"`
	Proposal        *Proposal    `json:"proposal"`
	ProposalDigest  string       `json:"proposalDigest"`
	ProposalStatus  string       `json:"proposalStatus"`
	ProposalExpires *time.Time   `json:"proposalExpires"`
	ResultUSN       int          `json:"resultUsn"`
	ResultNoteID    string       `json:"resultNoteId"`
	InputTokens     int          `json:"inputTokens"`
	OutputTokens    int          `json:"outputTokens"`
	CreatedAt       time.Time    `json:"createdAt"`
	UpdatedAt       time.Time    `json:"updatedAt"`
	Scope           Scope        `json:"scope"`
}

type Tasks struct {
	DB     *sql.DB
	Limits Limits
}

func validIDs(ids ...string) bool {
	for _, id := range ids {
		if !bson.IsObjectIdHex(id) {
			return false
		}
	}
	return true
}
func digest(value interface{}) string {
	raw, _ := json.Marshal(value)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// All account-local task transitions use one transaction lock. Partial unique
// indexes additionally protect invariants against future callers/worker modes.
func taskTx(ctx context.Context, db *sql.DB, owner string) (*sql.Tx, error) {
	return taskTransaction(ctx, db, owner, true)
}

func taskTransaction(ctx context.Context, db *sql.DB, owner string, requireAvailable bool) (*sql.Tx, error) {
	if !validIDs(owner) {
		return nil, ErrTask
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if err = LockNoteAccount(ctx, tx, owner); err != nil {
		tx.Rollback()
		return nil, err
	}
	var flag string
	if err = tx.QueryRowContext(ctx, `SELECT flag FROM users WHERE id=$1 FOR SHARE`, owner).Scan(&flag); err != nil || requireAvailable && flag != "A" {
		tx.Rollback()
		return nil, ErrTaskNotFound
	}
	return tx, nil
}

// LockNoteAccount also lets ordinary business writers participate in task
// arbitration. Keep the access/account lock order identical on every path;
// locks are released by commit/rollback, never by a separate connection.
func LockNoteAccount(ctx context.Context, tx *sql.Tx, owner string) error {
	if !validIDs(owner) {
		return ErrTask
	}
	if _, err := tx.ExecContext(ctx, accessReadLock); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "ai:tasks:"+owner)
	return err
}

func (s Tasks) NewSession(ctx context.Context, owner, noteID, profileID string, version int64, scope Scope, handoff ...*HandoffRequest) (Session, error) {
	if len(handoff) > 1 || len(handoff) == 1 && handoff[0] != nil && !validHandoff(handoff[0]) {
		return Session{}, ErrTask
	}
	var carry *HandoffRequest
	if len(handoff) == 1 {
		carry = handoff[0]
	}
	if !validIDs(owner, noteID, profileID) || version < 1 {
		return Session{}, ErrTask
	}
	scope, err := scope.normalized()
	if err != nil {
		return Session{}, err
	}
	tx, err := taskTx(ctx, s.DB, owner)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	var exists bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM notes n JOIN ai_profiles p ON p.user_id=n.user_id WHERE n.id=$1 AND n.user_id=$2 AND NOT n.is_deleted AND NOT n.is_trash AND `+nonPrivateNoteSQL("n")+` AND p.id=$3 AND p.version=$4)`, noteID, owner, profileID, version).Scan(&exists)
	if err != nil {
		return Session{}, err
	}
	if !exists {
		return Session{}, ErrTaskNotFound
	}
	hash := ""
	if carry != nil {
		hash = handoffRequestDigest(owner, noteID, profileID, version, scope, *carry)
		previous, e := s.existingHandoff(ctx, tx, owner, *carry, hash)
		if e != nil {
			return Session{}, e
		}
		if previous != nil {
			return *previous, nil
		}
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM ai_sessions WHERE user_id=$1 AND deleted_at IS NULL`, owner).Scan(&count); err != nil {
		return Session{}, err
	}
	if count >= s.Limits.effective().MaxSessions {
		return Session{}, ErrTaskLimit
	}
	result := Session{ID: bson.NewObjectId().Hex(), NoteID: noteID, ProfileID: profileID, ProfileVersion: version, Scope: scope}
	encoded, _ := json.Marshal(scope)
	err = tx.QueryRowContext(ctx, `INSERT INTO ai_sessions(id,user_id,note_id,profile_id,profile_version,scope) VALUES($1,$2,$3,$4,$5,$6) RETURNING created_at`, result.ID, owner, noteID, profileID, version, string(encoded)).Scan(&result.CreatedAt)
	if err != nil {
		return Session{}, err
	}
	if _, err = lockScope(ctx, tx, owner, result.ID); err != nil {
		return Session{}, err
	}
	if carry != nil {
		if err = s.attachHandoff(ctx, tx, owner, &result, *carry, hash); err != nil {
			if pg, ok := err.(*pq.Error); ok && pg.Code == "23505" {
				return Session{}, ErrTaskConflict
			}
			return Session{}, err
		}
	}
	return result, tx.Commit()
}

type StartRequest struct {
	RequestID      string `json:"requestId"`
	Message        string `json:"message"`
	USN            int    `json:"usn"`
	IncludeContent bool   `json:"includeContent"`
}

func (s Tasks) Start(ctx context.Context, owner, sessionID string, p StartRequest) (string, error) {
	if !validIDs(owner, sessionID) || len(p.RequestID) < 8 || len(p.RequestID) > 100 || len(p.Message) == 0 || len(p.Message) > 32000 || p.USN < 0 {
		return "", ErrTask
	}
	tx, err := taskTx(ctx, s.DB, owner)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	requestHash := digest(struct {
		Session string
		Request StartRequest
	}{sessionID, p})
	var previousID, previousHash string
	err = tx.QueryRowContext(ctx, `SELECT id,request_digest FROM ai_runs WHERE user_id=$1 AND request_id=$2`, owner, p.RequestID).Scan(&previousID, &previousHash)
	if err == nil {
		if previousHash != requestHash {
			return "", ErrTaskConflict
		}
		return previousID, nil
	}
	if err != sql.ErrNoRows {
		return "", err
	}
	var snapshot NoteSnapshot
	err = tx.QueryRowContext(ctx, `SELECT n.id,n.notebook_id,n.title,c.content,n.tags,n.usn,n.is_markdown FROM ai_sessions s JOIN notes n ON n.id=s.note_id AND n.user_id=s.user_id JOIN note_contents c ON c.id=n.id AND c.user_id=n.user_id JOIN ai_profiles p ON p.id=s.profile_id AND p.user_id=s.user_id AND p.version=s.profile_version WHERE s.id=$1 AND s.user_id=$2 AND s.deleted_at IS NULL AND NOT n.is_deleted AND NOT n.is_trash FOR SHARE OF n,c,p`, sessionID, owner).Scan(&snapshot.NoteID, &snapshot.NotebookID, &snapshot.Title, &snapshot.Content, pq.Array(&snapshot.Tags), &snapshot.USN, &snapshot.Markdown)
	if err == sql.ErrNoRows {
		return "", ErrTaskNotFound
	}
	if err != nil {
		return "", err
	}
	if snapshot.USN != p.USN {
		return "", ErrNoteChanged
	}
	scope, err := lockScope(ctx, tx, owner, sessionID)
	if err != nil {
		return "", err
	}
	if scope.Selection != nil && p.IncludeContent {
		return "", ErrTask
	}
	var pending bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ai_runs WHERE user_id=$1 AND (note_id=$2 OR write_note_id=$2) AND status='awaiting_approval')`, owner, snapshot.NoteID).Scan(&pending); err != nil {
		return "", err
	}
	if pending {
		return "", ErrTaskConflict
	}
	if len(snapshot.Content) > 1024*1024 || len(snapshot.Title) > 1000 || len(snapshot.Tags) > 100 {
		return "", ErrTaskLimit
	}
	for _, tag := range snapshot.Tags {
		if len(tag) > 100 {
			return "", ErrTaskLimit
		}
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM ai_runs WHERE user_id=$1 AND (status IN ('queued','running','awaiting_approval') OR created_at>now()-interval '1 day')`, owner).Scan(&count); err != nil {
		return "", err
	}
	if count >= s.Limits.effective().DailyRuns {
		return "", ErrTaskLimit
	}
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM ai_runs WHERE user_id=$1 AND status IN ('queued','running','awaiting_approval')`, owner).Scan(&count); err != nil {
		return "", err
	}
	if count >= s.Limits.effective().ActiveRuns {
		return "", ErrTaskLimit
	}
	raw, _ := json.Marshal(snapshot)
	id := bson.NewObjectId().Hex()
	_, err = tx.ExecContext(ctx, `INSERT INTO ai_runs(id,user_id,session_id,note_id,request_id,request_digest,expected_usn,message,include_content,status,snapshot) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'queued',$10)`, id, owner, sessionID, snapshot.NoteID, p.RequestID, requestHash, p.USN, p.Message, p.IncludeContent, string(raw))
	if pg, ok := err.(*pq.Error); ok && pg.Code == "23505" {
		return "", ErrTaskConflict
	}
	if err != nil {
		return "", err
	}
	if _, err = s.inheritHandoff(ctx, tx, owner, sessionID, id, p.IncludeContent); err != nil {
		return "", err
	}
	return id, tx.Commit()
}

const runColumns = `r.id,r.session_id,r.note_id,r.status,r.error_code,r.answer,r.message,r.snapshot,r.proposal,r.proposal_digest,r.proposal_status,r.proposal_expires,r.result_usn,r.input_tokens,r.output_tokens,r.created_at,r.updated_at,(SELECT scope FROM ai_sessions WHERE id=r.session_id),r.result_note_id`

type scanner interface{ Scan(...interface{}) error }

func scanRun(row scanner) (Run, error) {
	var r Run
	var snapshot, proposal, scope []byte
	err := row.Scan(&r.ID, &r.SessionID, &r.NoteID, &r.Status, &r.Error, &r.Answer, &r.Message, &snapshot, &proposal, &r.ProposalDigest, &r.ProposalStatus, &r.ProposalExpires, &r.ResultUSN, &r.InputTokens, &r.OutputTokens, &r.CreatedAt, &r.UpdatedAt, &scope, &r.ResultNoteID)
	if err == sql.ErrNoRows {
		return Run{}, ErrTaskNotFound
	}
	if err != nil {
		return Run{}, err
	}
	if err = json.Unmarshal(snapshot, &r.Snapshot); err != nil {
		return Run{}, err
	}
	if err = json.Unmarshal(scope, &r.Scope); err != nil {
		return Run{}, err
	}
	if len(proposal) > 0 {
		if err = json.Unmarshal(proposal, &r.Proposal); err != nil {
			return Run{}, err
		}
	}
	return r, nil
}

func (s Tasks) Get(ctx context.Context, owner, id string) (Run, error) {
	if !validIDs(owner, id) {
		return Run{}, ErrTask
	}
	return scanRun(s.DB.QueryRowContext(ctx, `SELECT `+runColumns+` FROM ai_runs r JOIN ai_sessions s ON s.id=r.session_id JOIN users u ON u.id=r.user_id JOIN notes n ON n.id=r.note_id AND n.user_id=r.user_id WHERE r.id=$1 AND r.user_id=$2 AND u.flag='A' AND s.deleted_at IS NULL AND NOT n.is_deleted AND NOT n.is_trash AND `+authorizedScopeSQL, id, owner))
}

func (s Tasks) Cancel(ctx context.Context, owner, id string, reject bool) (Run, error) {
	if !validIDs(owner, id) {
		return Run{}, ErrTask
	}
	tx, err := taskTx(ctx, s.DB, owner)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	proposalState := "invalidated"
	if reject {
		proposalState = "rejected"
	}
	_, err = tx.ExecContext(ctx, `UPDATE ai_runs SET status='cancelled',proposal_status=CASE WHEN proposal_status='pending' THEN $3 ELSE proposal_status END,lease_token='',lease_until=NULL,updated_at=now() WHERE id=$1 AND user_id=$2 AND status IN ('queued','running','awaiting_approval')`, id, owner, proposalState)
	if err != nil {
		return Run{}, err
	}
	if err = tx.Commit(); err != nil {
		return Run{}, err
	}
	return s.Get(ctx, owner, id)
}

// Sweep is safe across replicas. Queued rows themselves form the durable
// outbox; interrupted model executions fail rather than replaying tool calls.
func (s Tasks) Sweep(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, `UPDATE ai_runs r SET status='failed',error_code='aiContextUnavailable',proposal_status=CASE WHEN proposal_status='pending' THEN 'invalidated' ELSE proposal_status END,lease_token='',lease_until=NULL,updated_at=now() WHERE status IN ('queued','running','awaiting_approval') AND NOT EXISTS(SELECT 1 FROM ai_sessions s JOIN users u ON u.id=s.user_id JOIN notes n ON n.id=s.note_id AND n.user_id=s.user_id JOIN ai_profiles p ON p.id=s.profile_id AND p.user_id=s.user_id AND p.version=s.profile_version WHERE s.id=r.session_id AND s.deleted_at IS NULL AND u.flag='A' AND NOT n.is_deleted AND NOT n.is_trash AND `+authorizedScopeSQL+` AND (s.scope->'selection' IS NULL OR n.usn=(s.scope#>>'{selection,usn}')::integer))`); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE ai_runs SET status='failed',error_code=CASE WHEN status='running' THEN 'aiTaskInterrupted' ELSE 'aiProposalExpired' END,proposal_status=CASE WHEN proposal_status='pending' THEN 'expired' ELSE proposal_status END,lease_token='',lease_until=NULL,updated_at=now() WHERE (status='running' AND lease_until<now()) OR (status='awaiting_approval' AND proposal_expires<now())`)
	return err
}

type Work struct {
	Run            Run
	Owner          string
	ProfileID      string
	ProfileVersion int64
	Message        string
	IncludeContent bool
	Lease          string
}

func (s Tasks) Claim(ctx context.Context, id string) (Work, error) {
	if !validIDs(id) {
		return Work{}, ErrTask
	}
	var owner, sessionID string
	if err := s.DB.QueryRowContext(ctx, `SELECT user_id,session_id FROM ai_runs WHERE id=$1`, id).Scan(&owner, &sessionID); err != nil {
		return Work{}, ErrTaskNotFound
	}
	tx, err := taskTx(ctx, s.DB, owner)
	if err != nil {
		return Work{}, err
	}
	defer tx.Rollback()
	if _, err = lockScope(ctx, tx, owner, sessionID); err != nil {
		return Work{}, err
	}
	lease := bson.NewObjectId().Hex()
	result, err := tx.ExecContext(ctx, `UPDATE ai_runs r SET status='running',lease_token=$2,lease_until=now()+interval '5 minutes',updated_at=now() FROM ai_sessions s,notes n,ai_profiles p WHERE r.id=$1 AND r.status='queued' AND s.id=r.session_id AND s.deleted_at IS NULL AND n.id=r.note_id AND n.user_id=r.user_id AND NOT n.is_deleted AND NOT n.is_trash AND p.id=s.profile_id AND p.user_id=r.user_id AND p.version=s.profile_version`, id, lease)
	if err != nil {
		return Work{}, err
	}
	count, _ := result.RowsAffected()
	if count != 1 {
		return Work{}, ErrTaskConflict
	}
	w := Work{Owner: owner, Lease: lease}
	if w.Run, err = scanRun(tx.QueryRowContext(ctx, `SELECT `+runColumns+` FROM ai_runs r WHERE id=$1`, id)); err != nil {
		return Work{}, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT s.profile_id,s.profile_version,r.message,r.include_content FROM ai_runs r JOIN ai_sessions s ON s.id=r.session_id WHERE r.id=$1`, id).Scan(&w.ProfileID, &w.ProfileVersion, &w.Message, &w.IncludeContent); err != nil {
		return Work{}, err
	}
	return w, tx.Commit()
}

func (s Tasks) Finish(ctx context.Context, w Work, answer string, proposal *Proposal, input, output int, code string) error {
	if !validIDs(w.Owner, w.Run.ID, w.Lease) || len(answer) > 1024*1024 || input < 0 || output < 0 {
		return ErrTask
	}
	tx, err := taskTx(ctx, s.DB, w.Owner)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	scope, err := lockScope(ctx, tx, w.Owner, w.Run.SessionID)
	if err != nil {
		if !errors.Is(err, ErrNoteChanged) {
			return err
		}
		// A changed selected source must terminate the live lease, rather than
		// leave it running until expiry. Do not publish derived output/proposals.
		answer, proposal, code = "", nil, "aiNoteChanged"
	}
	if code == "" {
		if err = validateRunReferences(ctx, tx, w.Owner, w.Run.ID); err != nil {
			if !errors.Is(err, ErrNoteChanged) {
				return err
			}
			answer = ""
			proposal = nil
			code = "aiNoteChanged"
		}
	}
	state := "completed"
	proposalState := ""
	hash := ""
	var raw interface{}
	var expiry interface{}
	writeNoteID := ""
	if code != "" {
		state = "failed"
	} else if proposal != nil {
		if scope.Selection != nil || len(proposal.RichTextEdits) > 0 {
			var snapshot []byte
			var actual NoteSnapshot
			var included bool
			if err = tx.QueryRowContext(ctx, `SELECT snapshot,include_content FROM ai_runs WHERE id=$1 AND user_id=$2`, w.Run.ID, w.Owner).Scan(&snapshot, &included); err != nil {
				return err
			}
			if len(proposal.RichTextEdits) > 0 && !included {
				return ErrTask
			}
			if json.Unmarshal(snapshot, &actual) != nil || digest(actual) != digest(w.Run.Snapshot) {
				return ErrTaskConflict
			}
			if err = validateSelectionProposal(actual, *proposal, scope.Selection); err != nil {
				return err
			}
		}
		writeNoteID = w.Run.NoteID
		if proposal.Transfer != nil {
			if proposal.Title != "" || proposal.Content != "" || len(proposal.Tags) != 0 || len(proposal.RichTextEdits) > 0 || len(proposal.RichTextChanges) > 0 {
				return ErrTask
			}
			if err = validateTransfer(ctx, tx, w.Owner, w.Run, scope, *proposal.Transfer); err != nil {
				return err
			}
			writeNoteID = proposal.Transfer.Source.NoteID
		}
		if len(proposal.Content) > 1024*1024 || len(proposal.Title) > 1000 || len(proposal.Tags) > 100 {
			return ErrTask
		}
		for _, tag := range proposal.Tags {
			if len(tag) > 100 {
				return ErrTask
			}
		}
		if proposal.Transfer == nil {
			if err := ValidateRichTextProposal(w.Run.Snapshot, *proposal); err != nil {
				return err
			}
		}
		state = "awaiting_approval"
		proposalState = "pending"
		hash = digest(proposal)
		encoded, _ := json.Marshal(proposal)
		raw = string(encoded)
		expiry = time.Now().Add(30 * time.Minute)
	}
	result, err := tx.ExecContext(ctx, `UPDATE ai_runs SET status=$4,answer=$5,proposal=$6,proposal_digest=$7,proposal_status=$8,proposal_expires=$9,input_tokens=$10,output_tokens=$11,error_code=$12,write_note_id=$15,lease_token='',lease_until=NULL,updated_at=now() WHERE id=$1 AND user_id=$2 AND lease_token=$3 AND session_id=$13 AND note_id=$14 AND status='running' AND lease_until>now()`, w.Run.ID, w.Owner, w.Lease, state, answer, raw, hash, proposalState, expiry, input, output, code, w.Run.SessionID, w.Run.NoteID, writeNoteID)
	if pg, ok := err.(*pq.Error); ok && pg.Code == "23505" {
		return ErrTaskConflict
	}
	if err != nil {
		return err
	}
	count, _ := result.RowsAffected()
	if count != 1 {
		return ErrTaskConflict
	}
	return tx.Commit()
}
