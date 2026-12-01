package service

import (
	"testing"

	"github.com/gemsnote/gemsnote/app/info"
	"gopkg.in/mgo.v2/bson"
)

func TestNotebookTreePreservesPrivateAndUSN(t *testing.T) {
	id := bson.ObjectIdHex("507f1f77bcf86cd799439011")
	items := ParseAndSortNotebooks([]info.Notebook{{NotebookId: id, Title: "Private", IsPrivate: true, Usn: 7}}, true, false)
	if len(items) != 1 || !items[0].IsPrivate || items[0].Usn != 7 {
		t.Fatalf("notebook metadata lost in tree: %+v", items)
	}
}
