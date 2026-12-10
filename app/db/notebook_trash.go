package db

import (
	"database/sql"
	"errors"
	"github.com/lib/pq"
	"gopkg.in/mgo.v2/bson"
)

// NotebookTrash changes an entire owned subtree atomically. Trash is a state,
// not a deletion tombstone: notebook IDs and note membership remain intact.
func NotebookTrash(user, id, action string, withNotes bool, expected ...int) error {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return errors.New("saveFailed")
	}
	if !bson.IsObjectIdHex(user) || !bson.IsObjectIdHex(id) {
		return errors.New("notExists")
	}
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var next int
	if err = tx.QueryRow(`SELECT usn FROM users WHERE id=$1 FOR UPDATE`, user).Scan(&next); err != nil {
		return err
	}
	var trashed bool
	var usn int
	err = tx.QueryRow(`SELECT is_trash,usn FROM notebooks WHERE id=$1 AND user_id=$2 AND NOT is_deleted FOR UPDATE`, id, user).Scan(&trashed, &usn)
	if err == sql.ErrNoRows {
		return errors.New("notExists")
	}
	if err != nil {
		return err
	}
	if action == "trash" && trashed || action == "restore" && !trashed {
		return nil
	}
	if len(expected) > 0 && usn != expected[0] {
		return errors.New("conflict")
	}
	if action != "trash" && action != "restore" && action != "purge" {
		return errors.New("invalidRequest")
	}
	if action == "purge" && !trashed {
		return errors.New("invalidRequest")
	}
	if action == "trash" && !withNotes {
		var count int
		if err = tx.QueryRow(`SELECT (SELECT count(*) FROM notebooks WHERE user_id=$1 AND parent_notebook_id=$2 AND NOT is_deleted AND NOT is_trash)`, user, id).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return errors.New("笔记本下有子笔记本")
		}
		if err = tx.QueryRow(`SELECT count(*) FROM notes WHERE user_id=$1 AND notebook_id=$2 AND NOT is_deleted AND NOT is_trash`, user, id).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return errors.New("notebookHasNotes")
		}
	}
	rows, err := tx.Query(`WITH RECURSIVE tree(id) AS (SELECT id FROM notebooks WHERE id=$1 AND user_id=$2 AND NOT is_deleted UNION SELECT b.id FROM notebooks b JOIN tree t ON b.parent_notebook_id=t.id WHERE b.user_id=$2 AND NOT b.is_deleted) SELECT id FROM tree ORDER BY id`, id, user)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var s string
		if err = rows.Scan(&s); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	trash, deleted := action != "restore", action == "purge"
	// Each changed object receives a distinct USN; timestamps and bodies are preserved.
	for _, table := range []string{"notes", "notebooks"} {
		filter := "id"
		if table == "notes" {
			filter = "notebook_id"
		}
		var count int
		where := `user_id=$1 AND ` + filter + `=ANY($2) AND NOT is_deleted AND (is_trash<>$3 OR $4)`
		if err = tx.QueryRow(`SELECT count(*) FROM `+table+` WHERE `+where, user, pq.Array(ids), trash, deleted).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			continue
		}
		if err = tx.QueryRow(`UPDATE users SET usn=usn+$2 WHERE id=$1 RETURNING usn`, user, count).Scan(&next); err != nil {
			return err
		}
		_, err = tx.Exec(`WITH changed AS (SELECT id,row_number() OVER(ORDER BY id) AS seq FROM `+table+` WHERE `+where+`) UPDATE `+table+` t SET is_trash=$3,is_deleted=$4,usn=$5+changed.seq FROM changed WHERE t.id=changed.id`, user, pq.Array(ids), trash, deleted, next-count)
		if err != nil {
			return err
		}
	}
	if action == "restore" {
		_, err = tx.Exec(`UPDATE notebooks b SET parent_notebook_id=NULL WHERE b.id=$1 AND b.user_id=$2 AND b.parent_notebook_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM notebooks parent WHERE parent.id=b.parent_notebook_id AND parent.user_id=$2 AND NOT parent.is_deleted AND NOT parent.is_trash)`, id, user)
		if err != nil {
			return err
		}
	}
	// Aggregate each set once instead of re-scanning notes for every notebook
	// or tag. Counts and USNs still commit atomically with the trash transition.
	_, err = tx.Exec(`WITH counts AS MATERIALIZED (
		SELECT notebook_id,count(*) total FROM notes
		WHERE user_id=$1 AND notebook_id=ANY($2) AND NOT is_trash AND NOT is_deleted GROUP BY notebook_id
	) UPDATE notebooks b SET number_notes=COALESCE((SELECT total FROM counts WHERE notebook_id=b.id),0)
	WHERE b.user_id=$1 AND b.id=ANY($2)`, user, pq.Array(ids))
	if err != nil {
		return err
	}
	_, err = tx.Exec(`WITH counts AS MATERIALIZED (
		SELECT tag,count(*) total FROM (
			SELECT DISTINCT id,unnest(tags) tag FROM notes
			WHERE user_id=$1 AND NOT is_deleted AND NOT is_trash
		) labels GROUP BY tag
	), changed AS MATERIALIZED (
		SELECT t.id,COALESCE(c.total,0) total,row_number() OVER(ORDER BY t.id) seq
		FROM note_tags t LEFT JOIN counts c ON c.tag=t.tag
		WHERE t.user_id=$1 AND t.count<>COALESCE(c.total,0)
	), reserved AS (
		UPDATE users SET usn=usn+(SELECT count(*) FROM changed) WHERE id=$1 RETURNING usn
	) UPDATE note_tags t SET count=changed.total,
		usn=reserved.usn-(SELECT count(*) FROM changed)+changed.seq
	FROM changed,reserved WHERE t.id=changed.id`, user)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// EmptyTrash publishes deletion tombstones atomically for this user's trash.
// Active objects are excluded; bodies and identities remain available to sync's
// deletion protocol rather than disappearing before other clients see the USN.
func EmptyTrash(user string) (int, int, error) {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return 0, 0, errors.New("saveFailed")
	}
	if !bson.IsObjectIdHex(user) {
		return 0, 0, errors.New("notExists")
	}
	tx, err := p.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	var last int
	if err = tx.QueryRow(`SELECT usn FROM users WHERE id=$1 FOR UPDATE`, user).Scan(&last); err != nil {
		return 0, 0, err
	}
	counts := []int{0, 0}
	for index, table := range []string{"notes", "notebooks"} {
		if err = tx.QueryRow(`SELECT count(*) FROM `+table+` WHERE user_id=$1 AND is_trash AND NOT is_deleted`, user).Scan(&counts[index]); err != nil {
			return 0, 0, err
		}
		if counts[index] == 0 {
			continue
		}
		if err = tx.QueryRow(`UPDATE users SET usn=usn+$2 WHERE id=$1 RETURNING usn`, user, counts[index]).Scan(&last); err != nil {
			return 0, 0, err
		}
		if _, err = tx.Exec(`WITH removed AS(SELECT id,row_number() OVER(ORDER BY id) seq FROM `+table+` WHERE user_id=$1 AND is_trash AND NOT is_deleted) UPDATE `+table+` item SET is_deleted=true,usn=$2+removed.seq FROM removed WHERE item.id=removed.id`, user, last-counts[index]); err != nil {
			return 0, 0, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, 0, err
	}
	return counts[0], counts[1], nil
}

// Clients retain only trash titles, so archive tag references are renamed on
// the server without fetching or rewriting the archived bodies.
func RenameTrashTag(user, oldTag, newTag string) error {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok {
		return errors.New("saveFailed")
	}
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var next, count int
	if err = tx.QueryRow(`SELECT usn FROM users WHERE id=$1 FOR UPDATE`, user).Scan(&next); err != nil {
		return err
	}
	if err = tx.QueryRow(`SELECT count(*) FROM notes WHERE user_id=$1 AND is_trash AND NOT is_deleted AND $2=ANY(tags)`, user, oldTag).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	if err = tx.QueryRow(`UPDATE users SET usn=usn+$2 WHERE id=$1 RETURNING usn`, user, count).Scan(&next); err != nil {
		return err
	}
	_, err = tx.Exec(`WITH changed AS(SELECT id,row_number() OVER(ORDER BY id) seq FROM notes WHERE user_id=$1 AND is_trash AND NOT is_deleted AND $2=ANY(tags)) UPDATE notes n SET tags=ARRAY(SELECT v FROM unnest(array_replace(n.tags,$2,$3)) WITH ORDINALITY t(v,ord) GROUP BY v ORDER BY min(ord)),usn=$4+changed.seq FROM changed WHERE n.id=changed.id`, user, oldTag, newTag, next-count)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// TrashNotebookCounts avoids a separate count query for every archived notebook.
func TrashNotebookCounts(user string) (map[bson.ObjectId]int, error) {
	p, ok := globalDatabase.(*PostgresDatabase)
	if !ok || !bson.IsObjectIdHex(user) {
		return nil, errors.New("invalidRequest")
	}
	rows, err := p.db.Query(`SELECT notebook_id,count(*) FROM notes WHERE user_id=$1 AND is_trash AND NOT is_deleted GROUP BY notebook_id`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[bson.ObjectId]int{}
	for rows.Next() {
		var id string
		var count int
		if err = rows.Scan(&id, &count); err != nil {
			return nil, err
		}
		if bson.IsObjectIdHex(id) {
			counts[bson.ObjectIdHex(id)] = count
		}
	}
	return counts, rows.Err()
}
