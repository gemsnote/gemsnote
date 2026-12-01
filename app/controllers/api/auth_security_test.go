package api

import (
	"github.com/gemsnote/gemsnote/app/controllers"
	"github.com/revel/revel"
	"testing"
)

func TestAPI2IdentityCannotFallBackToCookieOrLegacySession(t *testing.T) {
	c := &revel.Controller{Session: map[string]interface{}{"UserId": "cookie-owner", "_userId": "token-owner", "_token": "old-token"}, ViewArgs: map[string]interface{}{}}
	base := ApiBaseContrller{controllers.BaseController{Controller: c}}
	if got := base.getUserId(); got != "" || base.getToken() != "" {
		t.Fatalf("API2 inherited old session identity = %q", got)
	}
	c.ViewArgs["Api2UserId"] = ""
	c.ViewArgs["Api2Token"] = ""
	if base.getUserId() != "" || base.getToken() != "" {
		t.Fatal("anonymous API2 inherited stale legacy credentials")
	}
	c.ViewArgs["Api2UserId"] = "api2-owner"
	c.ViewArgs["Api2Token"] = "api2-token"
	if base.getUserId() != "api2-owner" || base.getToken() != "api2-token" {
		t.Fatal("API2 credential not authoritative")
	}
}
