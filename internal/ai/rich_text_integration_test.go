package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"gopkg.in/mgo.v2/bson"
)

func TestRichTextTaskRequiresPersistedBodyGrantPostgres(t *testing.T) {
	for _, included := range []bool{false, true} {
		t.Run(map[bool]string{false: "metadata-only", true: "body-authorized"}[included], func(t *testing.T) {
			f := newTransferFixture(t)
			ctx := context.Background()
			f.exec(t, `UPDATE notes SET is_markdown=false WHERE id=$1`, f.note)
			f.exec(t, `UPDATE note_contents SET content='<p>Before</p>' WHERE id=$1`, f.note)
			session, err := f.tasks.NewSession(ctx, f.owner, f.note, f.profile.ID, f.profile.Version, Scope{})
			if err != nil {
				t.Fatal(err)
			}
			id, err := f.tasks.Start(ctx, f.owner, session.ID, StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Review rich content", USN: 10, IncludeContent: included})
			if err != nil {
				t.Fatal(err)
			}
			work, err := f.tasks.Claim(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			source, err := richTextSourceFor(work.Run.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			arguments, _ := json.Marshal(map[string]interface{}{"richTextEdits": []RichTextEdit{{Operation: "replaceText", NodeID: source.document.Nodes[0].ID, Text: richString("After")}}})
			if _, err := parseScopedProposal(string(arguments), work.Run.Snapshot, Scope{}, false); err != ErrTask {
				t.Fatal("body edits accepted without grant")
			}
			proposal, err := parseScopedProposal(string(arguments), work.Run.Snapshot, Scope{}, true)
			if err != nil {
				t.Fatal(err)
			}
			forged := work
			forged.IncludeContent = true
			err = f.tasks.Finish(ctx, forged, "Review", &proposal, 10, 5, "")
			if !included {
				if !errors.Is(err, ErrTask) {
					t.Fatal("forged worker body grant accepted", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			pending, err := f.tasks.Get(ctx, f.owner, id)
			if err != nil || pending.Status != "awaiting_approval" || pending.Proposal.Content != "<p>After</p>" {
				t.Fatal("rich proposal was not persisted", err)
			}
			f.exec(t, `UPDATE ai_runs SET include_content=false WHERE id=$1`, id)
			calls := 0
			_, err = f.tasks.Approve(ctx, f.owner, id, pending.ProposalDigest, func(context.Context, *sql.Tx, string, NoteSnapshot, Proposal) (int, error) { calls++; return 11, nil })
			if !errors.Is(err, ErrTask) || calls != 0 {
				t.Fatal("revoked body grant reached writer", err, calls)
			}
		})
	}
}

func TestRichTextToolAndSelectionBoundaries(t *testing.T) {
	before := NoteSnapshot{NoteID: "note", USN: 1, Content: "<p>Body</p>"}
	source, _ := richTextSourceFor(before)
	raw, _ := json.Marshal(map[string]interface{}{"richTextEdits": []RichTextEdit{{Operation: "replaceText", NodeID: source.document.Nodes[0].ID, Text: richString("After")}}})
	selection := &Selection{USN: 1, ContentDigest: ContentDigest(before.Content), Start: 0, End: 1, Mode: "reference"}
	if _, err := parseScopedProposal(string(raw), before, Scope{Selection: selection}, true); err == nil {
		t.Fatal("rich edits bypassed reference-only selection")
	}
	var body, meta map[string]interface{}
	json.Unmarshal(scopedTools(false, Scope{}, true)[1].Function.Parameters, &body)
	json.Unmarshal(scopedTools(false, Scope{}, false)[1].Function.Parameters, &meta)
	if body["properties"].(map[string]interface{})["richTextEdits"] == nil || meta["properties"].(map[string]interface{})["richTextEdits"] != nil {
		t.Fatal("body grant did not control rich tool schema")
	}
	for _, bad := range []string{`{"richTextEdits":null}`, `{"richTextEdits":[]}`, `{"content":"<p>raw</p>"}`, `{"richTextEdits":[{"operation":"replaceText","nodeId":"x","text":"new","html":"<script>"}]}`} {
		if _, err := parseScopedProposal(bad, before, Scope{}, true); err == nil {
			t.Fatal("invalid rich tool accepted", bad)
		}
	}
}
