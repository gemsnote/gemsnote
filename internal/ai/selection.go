package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"
)

// Selection positions count Unicode code points in the exact stored source,
// not UTF-8 bytes, UTF-16 units, rendered HTML, or normalized line endings.
type Selection struct {
	USN           int    `json:"usn"`
	ContentDigest string `json:"contentDigest"`
	Start         int    `json:"start"`
	End           int    `json:"end"`
	Mode          string `json:"mode"`
}

func (s Selection) valid() bool {
	return s.USN >= 0 && s.Start >= 0 && s.End > s.Start && s.End-s.Start <= 8000 && len(s.ContentDigest) == 64 && strings.Trim(s.ContentDigest, "0123456789abcdef") == "" && (s.Mode == "reference" || s.Mode == "replace")
}

func (s Selection) text(n NoteSnapshot) (string, error) {
	if !s.valid() || !utf8.ValidString(n.Content) {
		return "", ErrTask
	}
	if s.USN != n.USN || s.ContentDigest != ContentDigest(n.Content) {
		return "", ErrNoteChanged
	}
	runes := []rune(n.Content)
	if s.End > len(runes) || s.Mode == "replace" && !n.Markdown {
		return "", ErrTask
	}
	return string(runes[s.Start:s.End]), nil
}

// CurrentNote is an owner-only, versioned source for the client's selection
// dialog. It is never a model tool and never accepts a shared/foreign anchor.
func (s Tasks) CurrentNote(ctx context.Context, owner, id string) (NoteSnapshot, error) {
	var n NoteSnapshot
	if !validIDs(owner, id) {
		return n, ErrTask
	}
	err := s.DB.QueryRowContext(ctx, `SELECT n.id,n.notebook_id,n.title,c.content,n.tags,n.usn,n.is_markdown FROM notes n JOIN note_contents c ON c.id=n.id AND c.user_id=n.user_id JOIN users u ON u.id=n.user_id WHERE n.id=$1 AND n.user_id=$2 AND u.flag='A' AND NOT n.is_deleted AND NOT n.is_trash`, id, owner).Scan(&n.NoteID, &n.NotebookID, &n.Title, &n.Content, pq.Array(&n.Tags), &n.USN, &n.Markdown)
	if err == sql.ErrNoRows {
		return NoteSnapshot{}, ErrTaskNotFound
	}
	if err == nil && len(n.Content) > 1024*1024 {
		return NoteSnapshot{}, ErrTaskLimit
	}
	return n, err
}

func validateSelectionProposal(n NoteSnapshot, p Proposal, selection *Selection) error {
	if selection == nil {
		return nil
	}
	if len(p.RichTextEdits) > 0 || len(p.RichTextChanges) > 0 {
		return ErrTask
	}
	if _, err := selection.text(n); err != nil {
		return err
	}
	if p.Transfer != nil {
		return nil // A separately granted transfer does not rewrite content.
	}
	if !utf8.ValidString(p.Content) {
		return ErrTask
	}
	if selection.Mode == "reference" {
		if p.Content != n.Content {
			return ErrTask
		}
		return nil
	}
	runes := []rune(n.Content)
	prefix, suffix := string(runes[:selection.Start]), string(runes[selection.End:])
	if len(p.Content) < len(prefix)+len(suffix) || !strings.HasPrefix(p.Content, prefix) || !strings.HasSuffix(p.Content, suffix) {
		return ErrTask
	}
	return nil
}

func parseScopedProposal(arguments string, before NoteSnapshot, scope Scope, currentBody ...bool) (Proposal, error) {
	if scope.Selection == nil {
		return parseNoteProposal(arguments, before, len(currentBody) > 0 && currentBody[0])
	}
	if _, err := scope.Selection.text(before); err != nil {
		return Proposal{}, err
	}
	p, err := parseProposal(arguments, before)
	if err != nil {
		return Proposal{}, err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(arguments), &fields) != nil {
		return Proposal{}, ErrTask
	}
	if raw, changed := fields["content"]; changed {
		if scope.Selection.Mode != "replace" {
			return Proposal{}, ErrTask
		}
		var replacement *string
		if json.Unmarshal(raw, &replacement) != nil || replacement == nil {
			return Proposal{}, ErrTask
		}
		runes := []rune(before.Content)
		p.Content = string(runes[:scope.Selection.Start]) + *replacement + string(runes[scope.Selection.End:])
	}
	if len(p.Content) > 1024*1024 {
		return Proposal{}, ErrTaskLimit
	}
	return p, validateSelectionProposal(before, p, scope.Selection)
}

func validateSelectionCurrent(ctx context.Context, tx *sql.Tx, owner, noteID string, selection *Selection) error {
	if selection == nil {
		return nil
	}
	var n NoteSnapshot
	err := tx.QueryRowContext(ctx, `SELECT n.usn,n.is_markdown,c.content FROM notes n JOIN note_contents c ON c.id=n.id AND c.user_id=n.user_id WHERE n.id=$1 AND n.user_id=$2 AND NOT n.is_deleted AND NOT n.is_trash FOR SHARE OF n,c`, noteID, owner).Scan(&n.USN, &n.Markdown, &n.Content)
	if err == sql.ErrNoRows {
		return ErrTaskNotFound
	}
	if err != nil {
		return err
	}
	_, err = selection.text(n)
	return err
}
