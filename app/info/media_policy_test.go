package info

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMediaPolicyIsOnlyExposedByAPI2DTOs(t *testing.T) {
	n := Note{Title: "source", BlockExternalMedia: true}
	a := ApiNote{Title: "source", BlockExternalMedia: true}
	for _, value := range []interface{}{n, a, []ApiNote{a}, NoteAndContent{Note: n}} {
		b, err := json.Marshal(value)
		if err != nil || strings.Contains(string(b), "BlockExternalMedia") {
			t.Fatal("legacy JSON changed", string(b), err)
		}
	}
	for _, value := range []interface{}{NoteForAPI2(n), NotesForAPI2([]ApiNote{a})} {
		b, err := json.Marshal(value)
		if err != nil || !strings.Contains(string(b), `"BlockExternalMedia":true`) {
			t.Fatal("API2 lost policy", string(b), err)
		}
	}
}
