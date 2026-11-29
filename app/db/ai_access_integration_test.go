package db

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/gemsnote/gemsnote/internal/ai"
	"gopkg.in/mgo.v2/bson"
)

func (f *aiCopyFixture) replan(t *testing.T, operation string) {
	t.Helper()
	ctx := context.Background()
	if _, err := f.tasks.Cancel(ctx, f.owner, f.run.ID, true); err != nil {
		t.Fatal(err)
	}
	id, err := f.tasks.Start(ctx, f.owner, f.run.SessionID, ai.StartRequest{RequestID: bson.NewObjectId().Hex(), Message: "Review access", USN: 10})
	if err != nil {
		t.Fatal(err)
	}
	w, err := f.tasks.Claim(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.tasks.PlanTransfer(ctx, w, operation, "", f.target)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.tasks.Finish(ctx, w, "Review audience", &p, 10, 5, ""); err != nil {
		t.Fatal(err)
	}
	f.run, err = f.tasks.Get(ctx, f.owner, id)
	if err != nil {
		t.Fatal(err)
	}
}

func sharingFixture(t *testing.T, f aiCopyFixture) (a, b, c, disabled, member, group string) {
	t.Helper()
	a, b, c, disabled, member, group = bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex()
	f.exec(t, `INSERT INTO users(id,email,username,flag) VALUES($1,'a@test','direct','A'),($2,'b@test','source-book','A'),($3,'c@test','group-owner','A'),($4,'d@test','disabled','D'),($5,'e@test','group-member','A')`, a, b, c, disabled, member)
	f.exec(t, `INSERT INTO groups(id,user_id,title) VALUES($1,$2,'Readers')`, group, c)
	f.exec(t, `INSERT INTO group_users(id,group_id,user_id) VALUES($1,$2,$3)`, bson.NewObjectId().Hex(), group, member)
	f.exec(t, `INSERT INTO share_notes(id,user_id,note_id,to_user_id) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.owner, f.source, a)
	f.exec(t, `INSERT INTO share_notebooks(id,user_id,notebook_id,to_user_id) VALUES($1,$2,$3,$4),($5,$2,$6,$7)`, bson.NewObjectId().Hex(), f.owner, f.run.Proposal.Transfer.Source.NotebookID, b, bson.NewObjectId().Hex(), f.target, disabled)
	f.exec(t, `INSERT INTO share_notebooks(id,user_id,notebook_id,to_group_id) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.owner, f.target, group)
	return
}

func readerSet(readers []ai.AccessReader) map[string]bool {
	result := map[string]bool{}
	for _, r := range readers {
		result[r.UserID] = true
	}
	return result
}

func TestAITransferPreviewsActualReaders(t *testing.T) {
	for _, operation := range []string{"copy", "move"} {
		t.Run(operation, func(t *testing.T) {
			f := newAICopyFixture(t)
			a, b, c, disabled, member, _ := sharingFixture(t, f)
			// A parent's grants are not inherited by this target notebook.
			f.exec(t, `UPDATE notebooks SET parent_notebook_id=$2 WHERE id=$1`, f.target, f.run.Proposal.Transfer.Source.NotebookID)
			f.replan(t, operation)
			access := f.run.Proposal.Transfer.Access
			before, after := readerSet(access.Before), readerSet(access.After)
			want := 2
			if operation == "move" {
				want++
			}
			if len(before) != 2 || !before[a] || !before[b] || len(after) != want || !after[c] || !after[member] || after[disabled] || after[b] || after[a] != (operation == "move") || len(access.Digest) != 64 {
				t.Fatal("audience differs from direct/notebook/group permission rules", before, after)
			}
		})
	}
}

func TestAITransferRejectsSharingChangesWithoutUSN(t *testing.T) {
	for _, mutation := range []string{"grant", "membership", "enable-user", "username", "group-owner", "permission"} {
		t.Run(mutation, func(t *testing.T) {
			f := newAICopyFixture(t)
			a, b, _, disabled, _, group := sharingFixture(t, f)
			f.replan(t, "copy")
			switch mutation {
			case "grant":
				f.exec(t, `INSERT INTO share_notebooks(id,user_id,notebook_id,to_user_id) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.owner, f.target, a)
			case "membership":
				f.exec(t, `INSERT INTO group_users(id,group_id,user_id) VALUES($1,$2,$3)`, bson.NewObjectId().Hex(), group, b)
			case "enable-user":
				f.exec(t, `UPDATE users SET flag='A' WHERE id=$1`, disabled)
			case "username":
				f.exec(t, `UPDATE users SET username='changed' WHERE id=$1`, a)
			case "group-owner":
				f.exec(t, `UPDATE groups SET user_id=$2 WHERE id=$1`, group, b)
			case "permission":
				f.exec(t, `UPDATE share_notes SET perm=1 WHERE user_id=$1 AND note_id=$2`, f.owner, f.source)
			}
			called := false
			_, err := f.tasks.Approve(context.Background(), f.owner, f.run.ID, f.run.ProposalDigest, func(context.Context, *sql.Tx, string, ai.NoteSnapshot, ai.Proposal) (int, error) {
				called = true
				return 99, nil
			})
			if !errors.Is(err, ai.ErrSharingChanged) || called {
				t.Fatal("changed sharing reached the writer", err)
			}
		})
	}
}

func TestAITransferSerializesLegacyGrantMutation(t *testing.T) {
	f := newAICopyFixture(t)
	_, reader, _, _, _, _ := sharingFixture(t, f)
	f.replan(t, "copy")
	entered, finish := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-finish:
		default:
			close(finish)
		}
	}()
	done := make(chan error, 1)
	go func() {
		_, err := f.tasks.Approve(context.Background(), f.owner, f.run.ID, f.run.ProposalDigest, func(context.Context, *sql.Tx, string, ai.NoteSnapshot, ai.Proposal) (int, error) {
			close(entered)
			<-finish
			return 99, nil
		})
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("approval did not acquire its access boundary")
	}
	// A separate SQL connection represents an unchanged Legacy/API2 writer.
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err := f.db.ExecContext(ctx, `INSERT INTO share_notebooks(id,user_id,notebook_id,to_user_id) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.owner, f.target, reader)
	if err == nil || ctx.Err() == nil {
		close(finish)
		<-done
		t.Fatal("grant widened after check but before commit", err)
	}
	// The access guard must not intercept ordinary sync-counter updates.
	other, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	_, err = f.db.ExecContext(other, `UPDATE users SET usn=usn+1 WHERE id=$1`, reader)
	close(finish)
	approvalErr := <-done
	if err != nil || approvalErr != nil {
		t.Fatal("ordinary USN update or approval blocked", err, approvalErr)
	}
	f.exec(t, `INSERT INTO share_notebooks(id,user_id,notebook_id,to_user_id) VALUES($1,$2,$3,$4)`, bson.NewObjectId().Hex(), f.owner, f.target, reader)
}
