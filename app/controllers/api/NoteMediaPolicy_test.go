package api

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/gemsnote/gemsnote/app/controllers"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/revel/revel"
)

func TestMediaPolicyInputAndResponsesStayAPI2Only(t *testing.T) {
	for _, path := range []string{"/api2/client/note/add", "/api/note/addNote"} {
		for _, body := range []string{`{"BlockExternalMedia":true}`, `{"BlockExternalMedia":"true"}`, `{"BlockExternalMedia":false}`, `{}`} {
			u, _ := url.Parse(path)
			c := ApiNote{ApiBaseContrller{controllers.BaseController{&revel.Controller{Request: &revel.Request{URL: u}, Params: &revel.Params{JSON: []byte(body)}}}}}
			want := strings.HasPrefix(path, "/api2/") && strings.Contains(body, "true")
			if c.requestedMediaPolicy() != want {
				t.Fatal("unexpected policy grant", path, body)
			}
			data, _ := json.Marshal(c.notePayload(info.ApiNote{BlockExternalMedia: true}))
			if strings.Contains(string(data), "BlockExternalMedia") != strings.HasPrefix(path, "/api2/") {
				t.Fatal("legacy output changed", path, string(data))
			}
		}
	}
}
