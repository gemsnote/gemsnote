package db

import (
	"context"
	"testing"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/internal/ai"
)

func TestAIEditWriterRejectsTransfer(t *testing.T) {
	// A transfer must never fall through the edit writer and replace the
	// current note with its deliberately absent title/body/tag edit fields.
	_, err := WriteAINote(context.Background(), nil, "507f1f77bcf86cd799439011", ai.NoteSnapshot{NoteID: "507f1f77bcf86cd799439012"}, ai.Proposal{Transfer: &ai.TransferProposal{Operation: "copy"}}, info.EachHistory{})
	if err != ai.ErrTask {
		t.Fatal("transfer reached edit writer", err)
	}
}
