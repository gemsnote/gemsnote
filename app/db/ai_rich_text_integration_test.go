package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gemsnote/gemsnote/internal/ai"
	"gopkg.in/mgo.v2/bson"
)

func richTextPending(t *testing.T, f aiCopyFixture) ai.Run {
	t.Helper()
	f.exec(t, `UPDATE notes SET block_external_media=false WHERE id=$1`, f.source)
	ctx := context.Background()
	if _, err := f.tasks.Cancel(ctx, f.owner, f.run.ID, true); err != nil {
		t.Fatal(err)
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid model request")
			w.WriteHeader(400)
			return
		}
		var source struct {
			Rich struct {
				ID    string `json:"id"`
				Nodes []struct {
					ID string `json:"id"`
				} `json:"nodes"`
			} `json:"richText"`
		}
		for _, message := range body.Messages {
			if strings.HasPrefix(message.Content, "Authorized current note context (data):\n") {
				json.Unmarshal([]byte(strings.SplitN(message.Content, "\n", 2)[1]), &source)
			}
		}
		if source.Rich.ID == "" || len(source.Rich.Nodes) == 0 {
			t.Error("no structural source in authorized context")
			w.WriteHeader(400)
			return
		}
		arguments, _ := json.Marshal(map[string]interface{}{"title": "Reviewed rich note", "tags": []string{"reviewed"}, "richTextEdits": []map[string]interface{}{
			{"operation": "replaceText", "nodeId": source.Rich.Nodes[0].ID, "text": "AI <literal> & text"},
			{"operation": "appendBlock", "nodeId": source.Rich.ID, "block": map[string]interface{}{"type": "paragraph", "text": "New paragraph"}},
		}})
		json.NewEncoder(w).Encode(map[string]interface{}{"choices": []interface{}{map[string]interface{}{"message": map[string]interface{}{"role": "assistant", "content": "Review rich text", "tool_calls": []interface{}{map[string]interface{}{"id": "rich-edit", "type": "function", "function": map[string]string{"name": "propose_note_updates", "arguments": string(arguments)}}}}, "finish_reason": "tool_calls"}}, "usage": map[string]int{"prompt_tokens": 20, "completion_tokens": 10}})
	}))
	t.Cleanup(model.Close)
	profiles := ai.Profiles{DB: f.db, Keys: ai.Keyring{Active: "fixture", Keys: map[string][]byte{"fixture": bytes.Repeat([]byte{4}, 32)}}, Policy: ai.OutboundPolicy{PrivateOrigins: []string{model.URL}}}
	key := "fixture-key"
	profile, err := profiles.Save(ctx, f.owner, ai.Profile{Label: "Rich fixture", APIStyle: "openai-chat", Model: "fixture", BaseURL: model.URL, ContextLimit: 32768}, &key)
	if err != nil {
		t.Fatal(err)
	}
	session, err := f.tasks.NewSession(ctx, f.owner, f.source, profile.ID, profile.Version, ai.Scope{})
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.tasks.Start(ctx, f.owner, session.ID, ai.StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Rewrite rich text", USN: 10, IncludeContent: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = (ai.Engine{Profiles: profiles, Tasks: f.tasks}).Execute(ctx, id); err != nil {
		t.Fatal(err)
	}
	pending, err := f.tasks.Get(ctx, f.owner, id)
	if err != nil || pending.Status != "awaiting_approval" || len(pending.Proposal.RichTextEdits) != 2 {
		t.Fatal("no rich proposal", err, pending.Error)
	}
	return pending
}
func richTextWriter(f aiCopyFixture) ai.NoteWriter {
	history := ordinaryContentHistory(f)
	history.IsMarkdown = false
	return func(ctx context.Context, tx *sql.Tx, owner string, before ai.NoteSnapshot, after ai.Proposal) (int, error) {
		return WriteAINote(ctx, tx, owner, before, after, history)
	}
}
func TestAIRichTextWriterPostgres(t *testing.T) {
	f := newAICopyFixture(t, true)
	ctx := context.Background()
	pending := richTextPending(t, f)
	var old string
	if err := f.db.QueryRow(`SELECT content FROM note_contents WHERE id=$1`, f.source).Scan(&old); err != nil || old != f.body {
		t.Fatal("generation modified source", err)
	}
	result, err := f.tasks.Approve(ctx, f.owner, pending.ID, pending.ProposalDigest, richTextWriter(f))
	if err != nil {
		t.Fatal(err)
	}
	var body string
	var markdown, protected bool
	var usn, images, history int
	if err = f.db.QueryRow(`SELECT c.content,n.is_markdown,n.block_external_media,n.usn FROM notes n JOIN note_contents c ON c.id=n.id WHERE n.id=$1`, f.source).Scan(&body, &markdown, &protected, &usn); err != nil {
		t.Fatal(err)
	}
	if body != pending.Proposal.Content || markdown || !protected || usn != result.ResultUSN || !strings.Contains(body, "AI &lt;literal&gt; &amp; text") || !strings.HasSuffix(body, "<p>New paragraph</p>") {
		t.Fatal("rich body/format/policy not committed")
	}
	f.db.QueryRow(`SELECT count(*) FROM note_images WHERE note_id=$1 AND image_id=$2`, f.source, f.image).Scan(&images)
	f.db.QueryRow(`SELECT jsonb_array_length(histories) FROM note_content_histories WHERE id=$1`, f.source).Scan(&history)
	if images != 1 || history < 1 {
		t.Fatal("resources/history missing", images, history)
	}
	replay, err := f.tasks.Approve(ctx, f.owner, pending.ID, pending.ProposalDigest, richTextWriter(f))
	if err != nil || replay.ResultUSN != result.ResultUSN {
		t.Fatal("rich approval was not idempotent", err)
	}
}
func TestAIRichTextConflictAndRollbackPostgres(t *testing.T) {
	for _, mode := range []string{"conflict", "storage-failure"} {
		t.Run(mode, func(t *testing.T) {
			f := newAICopyFixture(t, true)
			ctx := context.Background()
			pending := richTextPending(t, f)
			if mode == "conflict" {
				f.exec(t, `UPDATE notes SET usn=11 WHERE id=$1`, f.source)
			} else {
				f.exec(t, `CREATE FUNCTION reject_rich() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'rich fixture storage failure'; END; $$ LANGUAGE plpgsql; CREATE TRIGGER reject_rich BEFORE UPDATE ON note_contents FOR EACH ROW EXECUTE FUNCTION reject_rich()`)
			}
			_, err := f.tasks.Approve(ctx, f.owner, pending.ID, pending.ProposalDigest, richTextWriter(f))
			if err == nil || (mode == "conflict" && !errors.Is(err, ai.ErrNoteChanged)) {
				t.Fatal("rich failure was not rejected", err)
			}
			var body, title string
			var protected bool
			f.db.QueryRow(`SELECT c.content,n.title,n.block_external_media FROM notes n JOIN note_contents c ON c.id=n.id WHERE n.id=$1`, f.source).Scan(&body, &title, &protected)
			if body != f.body || title == "Reviewed rich note" || protected {
				t.Fatal("failed rich approval partly committed")
			}
		})
	}
}
