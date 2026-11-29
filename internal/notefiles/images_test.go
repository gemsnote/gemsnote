package notefiles

import (
	"reflect"
	"testing"
)

func TestImageIDs(t *testing.T) {
	const id = "62c3e498ef0fb1000d000002"
	const cover = "62c3e498ef0fb1000d000003"
	body := "![image](/api2/file/getImage?fileId=" + id + "&noteId=ignored)" +
		`<img src="/file/outputImage?fileId=62C3E498EF0FB1000D000002">` +
		"/file/getImage?fileId=invalid000000000000000000 /file/getImage?fileId=" + id + "0"
	got := ImageIDs("/file/outputImage?fileId="+cover, body)
	if !reflect.DeepEqual(got, []string{cover, id}) {
		t.Fatalf("unexpected image IDs: %v", got)
	}
}
