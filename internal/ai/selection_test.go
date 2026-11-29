package ai

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gopkg.in/mgo.v2/bson"
)

func selectionFixture(body, mode string, start, end int) (NoteSnapshot, Scope) {
	n := NoteSnapshot{Content: body, USN: 10, Markdown: true, Title: "Title", Tags: []string{"keep"}}
	return n, Scope{Selection: &Selection{USN: n.USN, ContentDigest: ContentDigest(body), Start: start, End: end, Mode: mode}}
}

func TestSelectionUnicodeAndProposalBoundaries(t *testing.T) {
	n, scope := selectionFixture("私密\r\n😀珠玑\r\n结尾", "replace", 4, 7)
	if text, err := scope.Selection.text(n); err != nil || text != "😀珠玑" {
		t.Fatal("wrong source range", text, err)
	}
	p, err := parseScopedProposal(`{"content":"新😀片段","title":"New"}`, n, scope)
	if err != nil || p.Content != "私密\r\n新😀片段\r\n结尾" || p.Title != "New" || len(p.Tags) != 1 {
		t.Fatal("selection overwrote unrelated source", p, err)
	}
	if _, err = parseScopedProposal(`{"title":"New","content":null}`, n, scope); err == nil {
		t.Fatal("null replacement duplicated the complete source")
	}
	for _, candidate := range []string{"new whole body", "私密\r\nnew", "new\r\n结尾"} {
		p.Content = candidate
		if validateSelectionProposal(n, p, scope.Selection) == nil {
			t.Fatal("accepted an outside-selection rewrite", candidate)
		}
	}
	scope.Selection.Mode = "reference"
	if _, err = parseScopedProposal(`{"content":"new"}`, n, scope); err == nil {
		t.Fatal("read-only selection changed content")
	}
	if p, err = parseScopedProposal(`{"tags":[]}`, n, scope); err != nil || p.Content != n.Content {
		t.Fatal("metadata proposal lost full source", err)
	}
	n.Markdown = false
	if _, err = scope.Selection.text(n); err != nil {
		t.Fatal("rich-text reference selection rejected", err)
	}
	scope.Selection.Mode = "replace"
	if _, err = scope.Selection.text(n); err == nil {
		t.Fatal("rich-text selection replacement accepted")
	}
}

func TestSelectionValidation(t *testing.T) {
	n, scope := selectionFixture(strings.Repeat("字", 8001), "reference", 0, 8000)
	if _, err := scope.normalized(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Selection){
		func(s *Selection) { s.Start = -1 }, func(s *Selection) { s.End = s.Start },
		func(s *Selection) { s.End = 8001 }, func(s *Selection) { s.Mode = "all" },
		func(s *Selection) { s.USN = -1 }, func(s *Selection) { s.ContentDigest = strings.Repeat("z", 64) },
	} {
		bad := *scope.Selection
		change(&bad)
		if _, err := (Scope{Selection: &bad}).normalized(); err == nil {
			t.Fatal("invalid selection accepted", bad)
		}
	}
	bad := *scope.Selection
	bad.USN++
	if _, err := bad.text(n); !errors.Is(err, ErrNoteChanged) {
		t.Fatal("wrong selection version accepted", err)
	}
	bad = *scope.Selection
	bad.ContentDigest = ContentDigest("other")
	if _, err := bad.text(n); !errors.Is(err, ErrNoteChanged) {
		t.Fatal("wrong selection digest accepted", err)
	}
	bad = *scope.Selection
	bad.Start, bad.End = 8001, 8002
	if _, err := bad.text(n); err == nil {
		t.Fatal("out of bounds selection accepted")
	}
}

func TestSelectionScopePostgres(t *testing.T) {
	ctx := context.Background()
	f := newTransferFixture(t)
	body := "PRIVATE_PREFIX\r\n😀授权片段\r\nPRIVATE_SUFFIX"
	f.exec(t, `UPDATE note_contents SET content=$2 WHERE id=$1`, f.note, body)
	n, err := f.tasks.CurrentNote(ctx, f.owner, f.note)
	if err != nil || n.Content != body || n.USN != 10 {
		t.Fatal("current source", n, err)
	}
	if _, err = f.tasks.CurrentNote(ctx, f.owner, f.foreignNote); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal("foreign source disclosed", err)
	}
	_, scope := selectionFixture(body, "replace", len([]rune("PRIVATE_PREFIX\r\n")), len([]rune("PRIVATE_PREFIX\r\n😀授权片段")))
	scope.NotebookIDs, scope.IncludeContent = []string{f.from}, true
	for _, tamper := range []func(*Selection){func(s *Selection) { s.USN++ }, func(s *Selection) { s.ContentDigest = ContentDigest("forged source") }} {
		bad := *scope.Selection
		tamper(&bad)
		badScope := scope
		badScope.Selection = &bad
		if _, err = f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, badScope); !errors.Is(err, ErrNoteChanged) {
			t.Fatal("forged selection created a session", err)
		}
	}
	w := f.work(t, scope)
	if _, err = f.tasks.ReadContext(ctx, w, f.note, 0); err == nil {
		t.Fatal("other-note reader bypassed current selection")
	}
	if page, err := f.tasks.SearchContext(ctx, w, "PRIVATE_PREFIX", nil, "", 10); err != nil || len(page.Notes) != 0 {
		t.Fatal("search bypassed selected current source", page, err)
	}
	p, err := parseScopedProposal(`{"content":"替换片段"}`, w.Run.Snapshot, scope)
	if err != nil || p.Content != "PRIVATE_PREFIX\r\n替换片段\r\nPRIVATE_SUFFIX" {
		t.Fatal(p, err)
	}
	forged := w
	forged.Run.Snapshot.Content = "forged complete source"
	if err = f.tasks.Finish(ctx, forged, "Forged snapshot", &p, 1, 1, ""); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("worker altered the canonical selection snapshot", err)
	}
	bad := p
	bad.Content = "discard everything"
	if err = f.tasks.Finish(ctx, w, "Bad", &bad, 1, 1, ""); err == nil {
		t.Fatal("worker bypassed selection replacement boundary")
	}
	if err = f.tasks.Finish(ctx, w, "Good", &p, 1, 1, ""); err != nil {
		t.Fatal(err)
	}
	r, err := f.tasks.Get(ctx, f.owner, w.Run.ID)
	if err != nil || r.Status != "awaiting_approval" || r.Proposal.Content != p.Content {
		t.Fatal("selection proposal missing", err)
	}
	if _, err = f.tasks.Cancel(ctx, f.owner, w.Run.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = f.tasks.Start(ctx, f.owner, w.Run.SessionID, StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "bypass", USN: 10, IncludeContent: true}); !errors.Is(err, ErrTask) {
		t.Fatal("whole-content flag bypassed selection", err)
	}
	w = nextConversationWork(t, f, w)
	f.exec(t, `UPDATE notes SET usn=11 WHERE id=$1`, f.note)
	if err = f.tasks.ValidateContext(ctx, w); !errors.Is(err, ErrNoteChanged) {
		t.Fatal("changed source was reused", err)
	}
	if err = f.tasks.Finish(ctx, w, "stale answer", nil, 1, 1, ""); err != nil {
		t.Fatal("changed selection did not terminate", err)
	}
	r, err = f.tasks.Get(ctx, f.owner, w.Run.ID)
	if err != nil || r.Status != "failed" || r.Answer != "" || r.Error != "aiNoteChanged" {
		t.Fatal("stale result leaked", r.Status, r.Error, err)
	}
}

func TestQueuedSelectionChangedBeforeClaimPostgres(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	_, scope := selectionFixture("SECRET_SOURCE_BODY", "reference", 0, 6)
	session, err := f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, scope)
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.tasks.Start(ctx, f.owner, session.ID, StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Read only selected source", USN: 10})
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE notes SET usn=11 WHERE id=$1`, f.note)
	if _, err = f.tasks.Claim(ctx, id); !errors.Is(err, ErrNoteChanged) {
		t.Fatal("changed selection was claimed", err)
	}
	if err = f.tasks.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	r, err := f.tasks.Get(ctx, f.owner, id)
	if err != nil || r.Status != "failed" {
		t.Fatal("invalid queued selection never terminated", r.Status, err)
	}
}
