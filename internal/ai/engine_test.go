package ai

import "testing"

func TestProposalOnlyAppliesExplicitFields(t *testing.T) {
	before := NoteSnapshot{Title: "before", Content: "original markdown", Tags: []string{"keep"}, Markdown: true}
	proposal, err := parseProposal(`{"title":"after"}`, before)
	if err != nil || proposal.Title != "after" || proposal.Content != before.Content || len(proposal.Tags) != 1 {
		t.Fatal("implicit content change", err)
	}
	for _, arguments := range []string{`{}`, `{"noteId":"other"}`, `{"tools":["delete"]}`, `{"tags":[1]}`, `{"title":null}`, `{"title":"after"} {"content":"hidden"}`} {
		if _, err := parseProposal(arguments, before); err == nil {
			t.Fatalf("accepted invalid tool arguments: %s", arguments)
		}
	}
	before.Markdown = false
	if _, err := parseProposal(`{"content":"replace html"}`, before); err == nil {
		t.Fatal("rich text replacement allowed")
	}
	if proposal, err := parseProposal(`{"tags":[]}`, before); err != nil || len(proposal.Tags) != 0 || proposal.Content != before.Content {
		t.Fatal("rich text metadata proposal rejected", err)
	}
}

func TestScopeDoesNotGrantToolsImplicitly(t *testing.T) {
	if len(scopedTools(true, Scope{})) != 2 {
		t.Fatal("default scope advertises other-note tools")
	}
	tools := scopedTools(true, Scope{NotebookIDs: []string{"507f1f77bcf86cd799439011"}})
	if len(tools) != 5 {
		t.Fatal("authorized read tools missing")
	}
	for _, raw := range []string{`null`, `{"extra":"read all"}`, `{} {}`} {
		var args struct{}
		if decodeTool(raw, &args) == nil {
			t.Fatal("accepted hidden read parameters", raw)
		}
	}
	scope, err := (Scope{NotebookIDs: []string{"507F1F77BCF86CD799439011", "507f1f77bcf86cd799439011"}, IncludeContent: true}).normalized()
	if err != nil || len(scope.NotebookIDs) != 1 || scope.NotebookIDs[0] != "507f1f77bcf86cd799439011" {
		t.Fatal("invalid canonical scope", scope, err)
	}
	if _, err = (Scope{NotebookIDs: []string{"not-an-id"}}).normalized(); err == nil {
		t.Fatal("invalid scope ID accepted")
	}
}
