package ai

import (
	"context"
	"errors"
	"gopkg.in/mgo.v2/bson"
	"strings"
	"testing"
)

func TestHandoffInputValidation(t *testing.T) {
	p := HandoffRequest{SourceSessionID: bson.NewObjectId().Hex(), RequestID: bson.NewObjectId().Hex(), Digest: strings.Repeat("a", 64), Text: "User-confirmed 😀 summary"}
	if !validHandoff(&p) {
		t.Fatal("valid neutral input rejected")
	}
	for _, text := range []string{" ", strings.Repeat("字", 8001), "bad\x00", string([]byte{0xff})} {
		copy := p
		copy.Text = text
		if validHandoff(&copy) {
			t.Fatal("invalid summary accepted")
		}
	}
	p.Digest = strings.Repeat("Z", 64)
	if validHandoff(&p) {
		t.Fatal("invalid digest accepted")
	}
}
func completedHandoffSource(t *testing.T, f transferFixture, body bool, scope Scope) Work {
	t.Helper()
	ctx := context.Background()
	session, err := f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, scope)
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.tasks.Start(ctx, f.owner, session.ID, StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Discuss current note", USN: 10, IncludeContent: body})
	if err != nil {
		t.Fatal(err)
	}
	w, err := f.tasks.Claim(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(scope.NotebookIDs) > 0 {
		if _, err = f.tasks.ReadContext(ctx, w, f.reference, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err = f.tasks.Finish(ctx, w, "A public answer, without native thinking or credentials", nil, 10, 5, ""); err != nil {
		t.Fatal(err)
	}
	return w
}
func TestHandoffCreatesNeutralVersionPinnedConversationPostgres(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	scope := Scope{NotebookIDs: []string{f.from}, IncludeContent: true}
	source := completedHandoffSource(t, f, true, scope)
	draft, err := f.tasks.HandoffDraft(ctx, f.owner, source.Run.SessionID)
	if err != nil || len(draft.Messages) != 2 || len(draft.References) != 1 || !draft.IncludeContent {
		t.Fatal("invalid handoff draft", err)
	}
	p := HandoffRequest{SourceSessionID: draft.SourceSessionID, RequestID: bson.NewObjectId().Hex(), Digest: draft.Digest, Text: "User-edited summary <literal> 😀"}
	target, err := f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, scope, &p)
	if err != nil || target.Handoff == nil || target.Handoff.Text != p.Text {
		t.Fatal("handoff not created", err)
	}
	replay, err := f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, scope, &p)
	if err != nil || replay.ID != target.ID {
		t.Fatal("lost-response replay duplicated session", err)
	}
	changed := p
	changed.Text = "Different summary"
	if _, err = f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, scope, &changed); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("request id reused for different summary", err)
	}
	sessions, err := f.tasks.Sessions(ctx, f.owner, f.note)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range sessions {
		if s.ID == target.ID {
			found = s.Handoff != nil && s.Handoff.Text == p.Text
		}
	}
	if !found {
		t.Fatal("handoff lost on restore")
	}
	_, err = f.tasks.Start(ctx, f.owner, target.ID, StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Continue", USN: 10, IncludeContent: false})
	if !errors.Is(err, ErrHandoffContent) {
		t.Fatal("summary bypassed current body grant", err)
	}
	id, err := f.tasks.Start(ctx, f.owner, target.ID, StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Continue", USN: 10, IncludeContent: true})
	if err != nil {
		t.Fatal(err)
	}
	work, err := f.tasks.Claim(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := f.tasks.Conversation(ctx, work, true)
	if err != nil || len(conversation) != 1 || !strings.Contains(conversation[0].Content, p.Text) || conversation[0].Role != "user" {
		t.Fatal("neutral summary not forwarded", err)
	}
	f.exec(t, `UPDATE notes SET usn=usn+1 WHERE id=$1`, f.reference)
	if _, err = f.tasks.Conversation(ctx, work, true); !errors.Is(err, ErrContextChanged) {
		t.Fatal("stale inherited source accepted", err)
	}
	if err = f.tasks.ValidateContext(ctx, work); !errors.Is(err, ErrNoteChanged) {
		t.Fatal("inherited source not pinned on live task", err)
	}
}
func TestHandoffRejectsScopeIdentityAndReviewChangesPostgres(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	scope := Scope{NotebookIDs: []string{f.from}}
	source := completedHandoffSource(t, f, false, scope)
	if _, err := f.tasks.HandoffDraft(ctx, f.other, source.Run.SessionID); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal("foreign draft readable", err)
	}
	draft, err := f.tasks.HandoffDraft(ctx, f.owner, source.Run.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	p := HandoffRequest{SourceSessionID: draft.SourceSessionID, RequestID: bson.NewObjectId().Hex(), Digest: draft.Digest, Text: "Approved neutral summary"}
	if _, err = f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, Scope{}, &p); !errors.Is(err, ErrContextChanged) {
		t.Fatal("handoff scope shrunk without dropping derived data", err)
	}
	f.exec(t, `UPDATE notes SET usn=usn+1 WHERE id=$1`, f.note)
	if _, err = f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, scope, &p); !errors.Is(err, ErrContextChanged) {
		t.Fatal("reviewed source changed during confirmation", err)
	}
	f.exec(t, `UPDATE notes SET notebook_id=$2 WHERE id=$1`, f.reference, f.outside)
	if _, err = f.tasks.HandoffDraft(ctx, f.owner, source.Run.SessionID); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal("revoked source visible in draft", err)
	}
}
func TestHandoffDeletionAndPendingRunPostgres(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	source := completedHandoffSource(t, f, false, Scope{})
	draft, err := f.tasks.HandoffDraft(ctx, f.owner, source.Run.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	p := HandoffRequest{SourceSessionID: draft.SourceSessionID, RequestID: bson.NewObjectId().Hex(), Digest: draft.Digest, Text: "Continue from this summary"}
	target, err := f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, Scope{}, &p)
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.tasks.Start(ctx, f.owner, source.Run.SessionID, StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "In progress", USN: 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.tasks.HandoffDraft(ctx, f.owner, source.Run.SessionID); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("active session handed off", err)
	}
	if _, err = f.tasks.Cancel(ctx, f.owner, id, false); err != nil {
		t.Fatal(err)
	}
	if err = f.tasks.DeleteSession(ctx, f.owner, target.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, Scope{}, &p); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("deleted confirmation request unexpectedly recreated or failed internally", err)
	}
	var count int
	if err = f.db.QueryRow(`SELECT count(*) FROM ai_session_handoffs WHERE session_id=$1 AND summary<>''`, target.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("deleted summary retained", err)
	}
}

func TestHandoffReferencesProtectRestoredSummaryPostgres(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	scope := Scope{NotebookIDs: []string{f.from}, IncludeContent: true}
	source := completedHandoffSource(t, f, false, scope)
	draft, err := f.tasks.HandoffDraft(ctx, f.owner, source.Run.SessionID)
	if err != nil || draft.IncludeContent {
		t.Fatal("other-source body grant confused with current-note grant", err)
	}
	p := HandoffRequest{SourceSessionID: draft.SourceSessionID, RequestID: bson.NewObjectId().Hex(), Digest: draft.Digest, Text: "Reviewed reference summary"}
	target, err := f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, scope, &p)
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.tasks.Start(ctx, f.owner, target.ID, StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Continue", USN: 10})
	if err != nil {
		t.Fatal(err)
	}
	w, err := f.tasks.Claim(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := f.tasks.Conversation(ctx, w, false)
	if err != nil || len(messages) != 1 {
		t.Fatal("metadata-current summary could not use explicitly authorized other context", err)
	}
	f.exec(t, `UPDATE notes SET notebook_id=$2 WHERE id=$1`, f.reference, f.outside)
	if _, err = f.tasks.Get(ctx, f.owner, id); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal("revoked source leaked restored summary", err)
	}
	sessions, err := f.tasks.Sessions(ctx, f.owner, f.note)
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range sessions {
		if session.ID == target.ID {
			t.Fatal("revoked derived summary remained in session list")
		}
	}
}

func TestHandoffRetentionErasesPayloadKeepsConsentTombstonePostgres(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	scope := Scope{NotebookIDs: []string{f.from}}
	source := completedHandoffSource(t, f, false, scope)
	draft, err := f.tasks.HandoffDraft(ctx, f.owner, source.Run.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	p := HandoffRequest{SourceSessionID: draft.SourceSessionID, RequestID: bson.NewObjectId().Hex(), Digest: draft.Digest, Text: "Expired user summary"}
	target, err := f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, scope, &p)
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE ai_sessions SET created_at=now()-interval '31 days' WHERE id=$1`, target.ID)
	if err = f.tasks.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	var text string
	var count int
	if err = f.db.QueryRow(`SELECT summary FROM ai_session_handoffs WHERE session_id=$1`, target.ID).Scan(&text); err != nil || text != "" {
		t.Fatal("expired handoff payload retained or tombstone lost", err)
	}
	if err = f.db.QueryRow(`SELECT count(*) FROM ai_handoff_references WHERE session_id=$1`, target.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("expired inherited references retained", err)
	}
	if _, err = f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, scope, &p); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("expired confirmation recreated a session", err)
	}
}
