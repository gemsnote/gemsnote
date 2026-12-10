package controllers

import (
	"encoding/json"
	"github.com/revel/config"
	"github.com/revel/revel"
	"net/http/httptest"
	"testing"
)

func TestEmptyTrashRequiresExplicitConfirmation(t *testing.T) {
	old := revel.Config
	revel.Config = config.NewContext()
	defer func() { revel.Config = old }()
	for _, body := range []string{`{}`, `{"confirmed":false}`, `{"confirmed":"true"}`, `null`} {
		rec := httptest.NewRecorder()
		goResponse := &revel.GoResponse{Original: rec, Writer: rec}
		goResponse.Goheader = &revel.GoHeader{Source: goResponse}
		response := revel.NewResponse(goResponse)
		c := Api2{BaseController{&revel.Controller{Params: &revel.Params{JSON: []byte(body)}, Response: response, ViewArgs: map[string]interface{}{}}}}
		c.EmptyTrash().Apply(&revel.Request{}, response)
		var r struct {
			Ok  bool
			Msg string
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil || r.Ok || r.Msg != "invalidRequest" {
			t.Fatal("unconfirmed clear reached database", body, rec.Body.String(), err)
		}
	}
}
