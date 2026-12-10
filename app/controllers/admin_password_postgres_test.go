package controllers

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/app/lea"
	"github.com/gemsnote/gemsnote/app/service"
	"github.com/revel/config"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
)

func TestAdminPasswordResetAndInvitedLoginPostgres(t *testing.T) {
	dsn := os.Getenv("GEMSNOTE_PASSWORD_TEST_DB")
	if dsn == "" {
		t.Skip("requires disposable password reset PostgreSQL fixture")
	}
	if !strings.HasPrefix(dsn, "postgres://") || !strings.Contains(dsn, "@127.0.0.1:") || !strings.Contains(dsn, "/gemsnote_password_reset_test?") {
		t.Fatal("use isolated local password reset database")
	}
	base, _ := filepath.Abs("../..")
	t.Setenv("GEMSNOTE_DATABASE_DIR", filepath.Join(base, "database"))
	t.Setenv("GEMSNOTE_LOGIN_REDIS_URL", "redis://127.0.0.1:1/0")
	previous := revel.Config
	revel.Config = config.NewContext()
	defer func() { revel.Config = previous }()
	db.Init(dsn, "")
	defer db.Close()
	service.InitService()
	InitService()
	lea.InitVd()
	admin := bson.NewObjectId()
	if !db.Insert(db.Users, info.User{UserId: admin, Username: admin.Hex(), Role: info.RoleAdmin, Flag: info.FlagAvailable, CreatedTime: time.Now()}) {
		t.Fatal("admin insert")
	}
	name := "invited-" + bson.NewObjectId().Hex()
	user, msg := service.AuthS.CreateInvitedUser(name+"@example.test", name)
	if user.UserId == "" {
		t.Fatal("invitation failed", msg)
	}
	if _, err := service.AuthS.Login(name, "Reset-password-123"); err == nil {
		t.Fatal("invited user logged in without setting password")
	}
	controller := Web{BaseController{&revel.Controller{ViewArgs: map[string]interface{}{"Api2UserId": admin.Hex()}, Response: &revel.Response{}}}}
	controller.AdminResetPwd(user.UserId.Hex(), "Reset-password-123")
	stored := service.UserS.GetUser(user.UserId.Hex())
	if !lea.ComparePwd("Reset-password-123", stored.Pwd) {
		t.Fatal("admin reset failed to persist password")
	}
	if stored.Verified {
		t.Fatal("administrator password reset must not verify the user's email")
	}
	tokenLogin := func(password string) (int, map[string]interface{}) {
		t.Helper()
		payload, _ := json.Marshal(map[string]string{"email": name, "pwd": password})
		rawRequest := httptest.NewRequest("POST", "/api2/auth/login", strings.NewReader(string(payload)))
		rawRequest.Header.Set("Content-Type", "application/json")
		goRequest := &revel.GoRequest{Original: rawRequest}
		goRequest.Goheader = &revel.GoHeader{Source: goRequest}
		request := revel.NewRequest(goRequest)
		recorder := httptest.NewRecorder()
		goResponse := &revel.GoResponse{Original: recorder, Writer: recorder, Request: goRequest}
		goResponse.Goheader = &revel.GoHeader{Source: goResponse}
		response := revel.NewResponse(goResponse)
		api := Api2{BaseController{&revel.Controller{Request: request, Response: response, Params: &revel.Params{JSON: payload}, ViewArgs: map[string]interface{}{}}}}
		api.TokenLogin().Apply(request, response)
		var result map[string]interface{}
		if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
			t.Fatal("invalid login JSON", err)
		}
		return response.Status, result
	}
	if status, result := tokenLogin("Reset-password-123"); status != 200 || result["Ok"] != true || result["Token"] == "" {
		t.Fatal("unverified email prevented API2 login", status, result)
	}
	if _, result := tokenLogin("incorrect"); result["Msg"] != "wrongUsernameOrPassword" {
		t.Fatal("API2 must return a stable credentials code", result)
	}
	revel.Config.SetOption("login.failure.limit", "1")
	if status, result := tokenLogin("incorrect"); status != 429 || result["Msg"] != "tooManyAttempts" {
		t.Fatal("API2 must return a stable throttling code", status, result)
	}
	revel.Config.SetOption("login.failure.limit", "5")
	controller.AdminResetPwd(user.UserId.Hex(), "short")
	if !lea.ComparePwd("Reset-password-123", service.UserS.GetUser(user.UserId.Hex()).Pwd) {
		t.Fatal("invalid password replaced the working password")
	}
	if ok, _ := service.UserS.ResetPwd(user.UserId.Hex(), admin.Hex(), "Unauthorized-password"); ok {
		t.Fatal("ordinary user reset an administrator password")
	}
	for _, identity := range []string{name, user.Email} {
		if _, err := service.AuthS.Login(identity, "Reset-password-123"); err != nil {
			t.Fatalf("reset user cannot log in by %s: %v", identity, err)
		}
	}
	token := service.TokenS.NewToken(user.UserId.Hex(), user.Email, info.TokenPwd)
	if token == "" {
		t.Fatal("password recovery token")
	}
	if ok, msg := service.PwdS.UpdatePwd(token, "Recovery-password-456"); !ok {
		t.Fatal("password recovery failed", msg)
	}
	if _, err := service.AuthS.Login(name, "Recovery-password-456"); err != nil {
		t.Fatal("recovered login", err)
	}
	invitedName := "verify-" + bson.NewObjectId().Hex()
	invited, msg := service.AuthS.CreateInvitedUser(invitedName+"@example.test", invitedName)
	if invited.UserId == "" {
		t.Fatal("email invitation", msg)
	}
	verification := service.TokenS.NewToken(invited.UserId.Hex(), invited.Email, info.TokenActiveEmail)
	ok, msg, _, setup := service.UserS.VerifyEmailForPassword(verification)
	if !ok || setup == "" {
		t.Fatal("invitation verification", msg)
	}
	if ok, msg := service.PwdS.UpdatePwd(setup, "Initial-password-789"); !ok {
		t.Fatal("initial password setup", msg)
	}
	if _, err := service.AuthS.Login(invitedName, "Initial-password-789"); err != nil {
		t.Fatal("initial password login", err)
	}
}
