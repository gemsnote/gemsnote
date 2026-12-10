package db

import (
	"database/sql"
	"os"
	"testing"
	"time"

	"gopkg.in/mgo.v2/bson"
)

// Uses only a disposable local database; never points at an installation.
func TestNotebookTrashLargeSubtreePostgres(t *testing.T) {
	const dsn = "postgres://trash_test:trash_test@127.0.0.1:16539/gemsnote_notebook_trash_test?sslmode=disable"
	if os.Getenv("GEMSNOTE_TRASH_PERF_TEST_DB") != dsn {
		t.Skip("requires disposable trash performance PostgreSQL")
	}
	control, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	schema := "trash_test_" + bson.NewObjectId().Hex()
	if _, err = control.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	defer control.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
	conn, err := sql.Open("postgres", dsn+"&search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	raw, err := os.ReadFile("../../database/schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(string(raw)); err != nil {
		t.Fatal(err)
	}
	old := globalDatabase
	globalDatabase = &PostgresDatabase{db: conn}
	defer func() { globalDatabase = old }()
	user, root, other := bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex()
	exec := func(q string, args ...interface{}) {
		t.Helper()
		if _, e := conn.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec(`INSERT INTO users(id,email,username) VALUES($1,'test@example.test','fixture'),($2,'other@example.test','other')`, user, other)
	exec(`INSERT INTO notebooks(id,user_id,title) VALUES($1,$2,'Root')`, root, user)
	exec(`INSERT INTO notebooks(id,user_id,parent_notebook_id,title) SELECT substr(md5('book-'||i),1,24),$1,$2,'Child '||i FROM generate_series(1,100) i`, user, root)
	exec(`INSERT INTO notes(id,user_id,notebook_id,title,tags,created_time,updated_time) SELECT substr(md5('note-'||i),1,24),$1,CASE WHEN i%101=0 THEN $2 ELSE substr(md5('book-'||(i%100+1)),1,24) END,'Note '||i,ARRAY['common','tag-'||i,'tag-'||i], '2020-01-01','2021-01-01' FROM generate_series(1,2000) i`, user, root)
	exec(`INSERT INTO notes(id,user_id,notebook_id,title,tags) VALUES(substr(md5('foreign'),1,24),$1,$2,'Foreign',ARRAY['common'])`, other, root)
	exec(`INSERT INTO note_contents(id,user_id,content) SELECT id,user_id,repeat('original body ',100) FROM notes`)
	exec(`INSERT INTO note_tags(id,user_id,tag,count) SELECT substr(md5('tag-'||i),1,24),$1,'tag-'||i,1 FROM generate_series(1,2000) i`, user)
	exec(`INSERT INTO note_tags(id,user_id,tag,count) VALUES(substr(md5('common'),1,24),$1,'common',2000),(substr(md5('foreign-tag'),1,24),$2,'common',1)`, user, other)
	exec(`ANALYZE`)
	scan := func(row *sql.Row, dest ...interface{}) {
		t.Helper()
		if err := row.Scan(dest...); err != nil {
			t.Fatal(err)
		}
	}
	for _, action := range []string{"trash", "restore", "trash", "purge"} {
		start := time.Now()
		if err = NotebookTrash(user, root, action, true); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %s for 2000 notes, 101 notebooks, 2001 tags", action, time.Since(start))
		counts, err := TrashNotebookCounts(user)
		if err != nil {
			t.Fatal(err)
		}
		total := 0
		for _, count := range counts {
			total += count
		}
		wanted := 2000
		if action == "restore" || action == "purge" {
			wanted = 0
		}
		if total != wanted {
			t.Fatalf("incorrect archived counts: %d, want %d", total, wanted)
		}

		var notes, books, uniqueUSN, tagCount, foreign int
		scan(conn.QueryRow(`SELECT count(*),count(DISTINCT usn) FROM notes WHERE user_id=$1 AND is_trash=$2 AND is_deleted=$3`, user, action != "restore", action == "purge"), &notes, &uniqueUSN)
		scan(conn.QueryRow(`SELECT count(*) FROM notebooks WHERE user_id=$1 AND is_trash=$2 AND is_deleted=$3`, user, action != "restore", action == "purge"), &books)
		scan(conn.QueryRow(`SELECT count FROM note_tags WHERE user_id=$1 AND tag='common'`, user), &tagCount)
		scan(conn.QueryRow(`SELECT count(*) FROM notes WHERE user_id=$1 AND NOT is_trash AND NOT is_deleted`, other), &foreign)
		expectedTags := 0
		if action == "restore" {
			expectedTags = 2000
		}
		if notes != 2000 || uniqueUSN != 2000 || books != 101 || tagCount != expectedTags || foreign != 1 {
			t.Fatalf("incomplete batch: notes=%d usn=%d books=%d tags=%d foreign=%d", notes, uniqueUSN, books, tagCount, foreign)
		}
		var changed int
		scan(conn.QueryRow(`SELECT count(*) FROM notes n JOIN note_contents c ON c.id=n.id WHERE n.user_id=$1 AND (n.created_time<>'2020-01-01'::timestamptz OR n.updated_time<>'2021-01-01'::timestamptz OR c.content<>repeat('original body ',100))`, user), &changed)
		if changed != 0 {
			t.Fatal("batch changed original timestamps or bodies")
		}
	}
}
