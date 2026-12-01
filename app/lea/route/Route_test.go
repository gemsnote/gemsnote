package route

import (
	"os"
	"strings"
	"testing"
)

func TestLegacyAPIPathsAreRemovedWithoutBlockingAPI2(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{path: "/api/note/deleteNote", want: true},
		{path: "/api/system/version", want: true},
		{path: "/API/auth/login", want: true},
		{path: "/api2/note/deleteNote", want: false},
		{path: "/api2/notebook/addNotebook", want: false},
		{path: "/api2/attachments", want: false},
		{path: "/api", want: true},
	} {
		if got := removedAPIPath(tc.path); got != tc.want {
			t.Errorf("removedAPIPath(%q) = %t, want %t", tc.path, got, tc.want)
		}
	}
}

func TestRoutesDoNotPublishRemovedAPI(t *testing.T) {
	routes, err := os.ReadFile("../../../conf/routes")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(routes), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if removedAPIPath(fields[1]) {
			t.Fatalf("removed API route still published: %s", line)
		}
	}
}
