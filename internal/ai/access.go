package ai

import (
	"context"
	"database/sql"
	"errors"
	"sort"

	"github.com/lib/pq"
)

var ErrSharingChanged = errors.New("aiSharingChanged")
var ErrTransferNoop = errors.New("aiTransferNoop")

// The two-key advisory namespace is separate from the account task locks.
// Statement triggers take the exclusive side before acquiring row locks, so
// legacy/API2 grant and group mutations participate without changing their
// request/response contracts. User USN/password updates do not take this lock.
const accessReadLock = `SELECT pg_advisory_xact_lock_shared(1095321377,1)`
const AccessSchema = `CREATE OR REPLACE FUNCTION gemsnote_ai_access_guard() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN PERFORM pg_advisory_xact_lock(1095321377,1); RETURN NULL; END $$;
DO $$ DECLARE tab TEXT; BEGIN
 FOREACH tab IN ARRAY ARRAY['share_notes','share_notebooks','groups','group_users'] LOOP
  EXECUTE format('DROP TRIGGER IF EXISTS gemsnote_ai_access_guard ON %I',tab);
  EXECUTE format('CREATE TRIGGER gemsnote_ai_access_guard BEFORE INSERT OR UPDATE OR DELETE ON %I FOR EACH STATEMENT EXECUTE FUNCTION gemsnote_ai_access_guard()',tab);
 END LOOP;
END $$;
DROP TRIGGER IF EXISTS gemsnote_ai_access_identity ON users;
CREATE TRIGGER gemsnote_ai_access_identity BEFORE UPDATE OF username,flag ON users FOR EACH STATEMENT EXECUTE FUNCTION gemsnote_ai_access_guard();
DROP TRIGGER IF EXISTS gemsnote_ai_access_users ON users;
CREATE TRIGGER gemsnote_ai_access_users BEFORE INSERT OR DELETE ON users FOR EACH STATEMENT EXECUTE FUNCTION gemsnote_ai_access_guard();`

type AccessReader struct {
	UserID   string `json:"userId"`
	Username string `json:"username"`
}

type TransferAccess struct {
	Before []AccessReader `json:"before"`
	After  []AccessReader `json:"after"`
	Digest string         `json:"digest"`
}

// Match ShareService.HasReadPerm: direct note grants plus grants on its exact
// notebook. Parent notebook grants are not inherited. Group owners and rows
// in group_users are both members, including historical dangling group rows.
func transferAccess(ctx context.Context, tx *sql.Tx, owner string, p TransferProposal) (TransferAccess, error) {
	preview := TransferAccess{Before: []AccessReader{}, After: []AccessReader{}}
	type grant struct {
		Kind, ID, Resource, ToUser, ToGroup string
		Perm                                int
	}
	type group struct{ ID, Owner, Title string }
	type member struct{ ID, Group, User string }
	type user struct{ ID, Name, Flag string }
	data := struct {
		Grants  []grant
		Groups  []group
		Members []member
		Users   []user
	}{}
	rows, err := tx.QueryContext(ctx, `SELECT 'note',id,note_id,COALESCE(to_user_id::text,''),COALESCE(to_group_id::text,''),perm FROM share_notes WHERE user_id=$1 AND note_id=$2
 UNION ALL SELECT 'notebook',id,notebook_id,COALESCE(to_user_id::text,''),COALESCE(to_group_id::text,''),perm FROM share_notebooks WHERE user_id=$1 AND notebook_id=ANY($3)
 ORDER BY 1,2 LIMIT 201`, owner, p.Source.NoteID, pq.Array([]string{p.Source.NotebookID, p.TargetNotebook.ID}))
	if err != nil {
		return preview, err
	}
	groupIDs, userIDs := []string{}, []string{}
	for rows.Next() {
		var g grant
		if err = rows.Scan(&g.Kind, &g.ID, &g.Resource, &g.ToUser, &g.ToGroup, &g.Perm); err != nil {
			rows.Close()
			return preview, err
		}
		data.Grants = append(data.Grants, g)
		if g.ToGroup != "" {
			groupIDs = append(groupIDs, g.ToGroup)
		}
		if g.ToUser != "" {
			userIDs = append(userIDs, g.ToUser)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(data.Grants) > 200 {
		if err == nil {
			err = ErrTaskLimit
		}
		return preview, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT id,user_id,title FROM groups WHERE id=ANY($1) ORDER BY id LIMIT 201`, pq.Array(groupIDs))
	if err != nil {
		return preview, err
	}
	for rows.Next() {
		var g group
		if err = rows.Scan(&g.ID, &g.Owner, &g.Title); err != nil {
			rows.Close()
			return preview, err
		}
		data.Groups = append(data.Groups, g)
		userIDs = append(userIDs, g.Owner)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return preview, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT id,group_id,user_id FROM group_users WHERE group_id=ANY($1) ORDER BY group_id,id LIMIT 201`, pq.Array(groupIDs))
	if err != nil {
		return preview, err
	}
	for rows.Next() {
		var m member
		if err = rows.Scan(&m.ID, &m.Group, &m.User); err != nil {
			rows.Close()
			return preview, err
		}
		data.Members = append(data.Members, m)
		userIDs = append(userIDs, m.User)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(data.Members) > 200 {
		if err == nil {
			err = ErrTaskLimit
		}
		return preview, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT id,username,flag FROM users WHERE id=ANY($1) ORDER BY id LIMIT 201`, pq.Array(userIDs))
	if err != nil {
		return preview, err
	}
	people := map[string]user{}
	for rows.Next() {
		var u user
		if err = rows.Scan(&u.ID, &u.Name, &u.Flag); err != nil {
			rows.Close()
			return preview, err
		}
		data.Users = append(data.Users, u)
		people[u.ID] = u
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(data.Users) > 200 {
		if err == nil {
			err = ErrTaskLimit
		}
		return preview, err
	}
	before, after := map[string]bool{}, map[string]bool{}
	for _, g := range data.Grants {
		ids := []string{g.ToUser}
		if g.ToGroup != "" {
			for _, group := range data.Groups {
				if group.ID == g.ToGroup {
					ids = append(ids, group.Owner)
				}
			}
			for _, m := range data.Members {
				if m.Group == g.ToGroup {
					ids = append(ids, m.User)
				}
			}
		}
		for _, id := range ids {
			if id == owner || people[id].Flag != "A" {
				continue
			}
			if g.Kind == "note" || g.Resource == p.Source.NotebookID {
				before[id] = true
			}
			if (g.Kind == "note" && p.Operation == "move") || (g.Kind == "notebook" && g.Resource == p.TargetNotebook.ID) {
				after[id] = true
			}
		}
	}
	for _, entry := range []struct {
		set map[string]bool
		out *[]AccessReader
	}{{before, &preview.Before}, {after, &preview.After}} {
		ids := []string{}
		for id := range entry.set {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			u := people[id]
			*entry.out = append(*entry.out, AccessReader{UserID: id, Username: u.Name})
		}
	}
	preview.Digest = digest(data)
	return preview, nil
}
