package controllers

import (
	"github.com/revel/revel"
	"testing"
)

func TestLegacyMutationAliasesCannotUseGETOrCrossSiteForms(t *testing.T) {
	for _, target := range [][2]string{
		{"Web", "AdminSettings"}, {"Web", "Save"}, {"Web", "VerifyEmail"},
		{"Tag", "DeleteTag"}, {"Album", "DeleteAlbum"}, {"File", "CopyImage"},
		{"File", "PasteImageV2"}, {"File", "CleanupImageUpload"}, {"File", "FutureAction"},
	} {
		t.Run(target[0]+"/"+target[1], func(t *testing.T) {
			assertMutationGuard(t, target[0], target[1])
		})
	}
	for controller, methods := range legacyReadActions {
		for method := range methods {
			c := cookieAuthenticatedController("/"+controller+"/"+method, "")
			c.Name, c.MethodName = controller, method
			c.Request.Method = "GET"
			c.Response = &revel.Response{}
			if WebMutationInterceptor(c) != nil {
				t.Errorf("legacy read %s.%s was blocked", controller, method)
			}
		}
	}
}

func assertMutationGuard(t *testing.T, controller, method string) {
	t.Helper()
	target := [2]string{controller, method}
	c := cookieAuthenticatedController("/"+target[0]+"/"+target[1], "")
	c.Name, c.MethodName = target[0], target[1]
	c.Response = &revel.Response{}
	c.Request.Method = "GET"
	if WebMutationInterceptor(c) == nil || c.Response.Status != 405 {
		t.Fatalf("unsafe GET allowed: %v", target)
	}
	c.Request.Method = "POST"
	if WebMutationInterceptor(c) == nil || c.Response.Status != 403 {
		t.Fatalf("cross-site form allowed: %v", target)
	}
	c.Request.Header.Server.(*revel.GoHeader).Source.(*revel.GoRequest).Original.Header.Set("X-Requested-With", "XMLHttpRequest")
	if WebMutationInterceptor(c) != nil {
		t.Fatalf("same-origin POST blocked: %v", target)
	}
}

func TestPublicAPI2DownloadClearsCookieIdentity(t *testing.T) {
	c := cookieAuthenticatedController("/api2/attach/download", "")
	c.Name, c.MethodName = "Attach", "Download"
	if AuthInterceptor(c) != nil {
		t.Fatal("public file endpoint should perform its own authorization")
	}
	if (BaseController{c}).GetUserId() != "" {
		t.Fatal("public download inherited cookie identity")
	}
}

func TestRetiredSuggestionReturnsGone(t *testing.T) {
	c := cookieAuthenticatedController("/index/suggestion", "")
	c.Name, c.MethodName = "Index", "Suggestion"
	c.Response = &revel.Response{}
	if !needValidate(c.Name, c.MethodName) {
		t.Fatal("suggestions still declared public")
	}
	if (Index{BaseController{c}}).Suggestion() == nil || c.Response.Status != 410 {
		t.Fatalf("retired suggestion returned %d", c.Response.Status)
	}
}
