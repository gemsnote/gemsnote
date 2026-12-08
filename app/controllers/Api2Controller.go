package controllers

// API2 is the versioned browser/client API facade.  It deliberately reuses
// the existing service-backed Web actions so that the first migration phase
// cannot introduce a second implementation of note permissions or conflict
// handling.  The facade accepts JSON bodies for core note operations and lives
// under /api2; the legacy /api routes are untouched.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/app/service"
	appversion "github.com/gemsnote/gemsnote/app/version"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
)

type Api2 struct{ BaseController }

// TokenLogin is the API2 desktop login contract. Authentication, public user
// profile and protocol version are intentionally returned in one round trip.
func (c Api2) TokenLogin() revel.Result {
	var p struct{ Email, Pwd string }
	if len(c.Params.JSON) > 0 {
		if err := c.body(&p); err != nil {
			return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
		}
	} else {
		p.Email = c.Params.Form.Get("email")
		p.Pwd = c.Params.Form.Get("pwd")
	}
	clientIP := ClientIP(c.Controller)
	if allowed, _ := service.LoginAttempts.Allow(p.Email, clientIP); !allowed {
		c.Response.Status = 429
		return c.RenderJSON(info.Re{Ok: false, Msg: c.Message("tooManyAttempts")})
	}
	user, err := authService.Login(p.Email, p.Pwd)
	if err != nil {
		service.LoginAttempts.Failure(p.Email, clientIP)
		if errors.Is(err, service.ErrUserDisabled) {
			return c.RenderJSON(info.Re{Ok: false, Msg: "userDisabled"})
		}
		return c.RenderJSON(info.Re{Ok: false, Msg: c.Message("wrongUsernameOrPassword")})
	}
	service.LoginAttempts.Success(p.Email, clientIP)
	token, tokenErr := service.NewAPIToken()
	if tokenErr != nil {
		revel.AppLog.Error("API token generation failed", "error", tokenErr)
		c.Response.Status = 500
		return c.RenderJSON(info.Re{Ok: false, Msg: "tokenGenerationFailed"})
	}
	if !sessionService.SetUserId(token, user.UserId.Hex()) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "sessionCreationFailed"})
	}
	return c.RenderJSON(map[string]interface{}{
		"Ok":     true,
		"Token":  token,
		"User":   info.ApiUser{UserId: user.UserId.Hex(), Username: user.Username, Email: user.Email, Verified: user.Verified, Logo: user.Logo},
		"Server": map[string]string{"Name": "gemsnote", "Version": appversion.API, "AppVersion": appversion.Current, "MinVersion": appversion.MinimumClient},
	})
}

func (c Api2) Login() revel.Result {
	var p struct{ Email, Pwd, Captcha string }
	if len(c.Params.JSON) > 0 {
		if err := c.body(&p); err != nil {
			return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
		}
	} else {
		// Desktop bridge and older clients submit the login form as
		// application/x-www-form-urlencoded. Keep that transport supported
		// while JSON remains the preferred API2 format.
		p.Email = c.Params.Form.Get("email")
		p.Pwd = c.Params.Form.Get("pwd")
		p.Captcha = c.Params.Form.Get("captcha")
	}
	return (Auth{c.BaseController}).DoLogin(p.Email, p.Pwd, p.Captcha)
}

func (c Api2) Logout() revel.Result {
	AuthenticateAPI2(c.Controller, sessionService)
	sessionID := c.GetApi2Token()
	if sessionID == "" {
		sessionID = c.Session.ID()
	}
	sessionService.Clear(sessionID)
	c.ClearSession()
	return c.RenderJSON(info.Re{Ok: true})
}

func (c Api2) RequestPasswordReset() revel.Result {
	var p struct {
		Email string `json:"email"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	return (Auth{c.BaseController}).DoFindPassword(p.Email)
}

func (c Api2) ResetPassword() revel.Result {
	var p struct {
		Token string `json:"token"`
		Pwd   string `json:"pwd"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	return (Auth{c.BaseController}).FindPasswordUpdate(p.Token, p.Pwd)
}

func (c Api2) body(v interface{}) error {
	// Revel parses application/json before invoking the action and stores the
	// bytes in Params.JSON. Reading Request.GetBody here would return an empty
	// reader, which caused every API2 write to report invalidJSON.
	if len(c.Params.JSON) > 0 {
		return c.Params.BindJSON(v)
	}
	reader := c.Request.GetBody()
	if reader == nil {
		return io.EOF
	}
	b, err := io.ReadAll(reader)
	if err == nil {
		return json.Unmarshal(b, v)
	}
	return err
}

func (c Api2) Bootstrap() revel.Result { return (Web{c.BaseController}).Bootstrap() }

func (c Api2) ReorderNotebooks() revel.Result {
	var p struct {
		NotebookIDs []string `json:"notebookIds"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	order, msg := validateNotebookOrder(c.GetUserId(), p.NotebookIDs, notebookService.GetNotebookById)
	if msg != "" {
		return c.RenderJSON(info.Re{Ok: false, Msg: msg})
	}
	return c.RenderJSON(notebookService.SortNotebooks(c.GetUserId(), order))
}

func validateNotebookOrder(userID string, ids []string, lookup func(string) info.Notebook) (map[string]int, string) {
	if !bson.IsObjectIdHex(userID) {
		return nil, "noAuth"
	}
	if len(ids) < 1 || len(ids) > 5000 {
		return nil, "invalidNotebook"
	}
	order := map[string]int{}
	parent := ""
	for i, id := range ids {
		if !bson.IsObjectIdHex(id) {
			return nil, "invalidNotebook"
		}
		if _, exists := order[id]; exists {
			return nil, "invalidNotebook"
		}
		nb := lookup(id)
		if nb.UserId.Hex() != userID || nb.IsDeleted {
			return nil, "noAuth"
		}
		if i == 0 {
			parent = nb.ParentNotebookId.Hex()
		} else if parent != nb.ParentNotebookId.Hex() {
			return nil, "invalidParentNotebook"
		}
		order[id] = i
	}
	return order, ""
}

func (c Api2) MoveNotebook() revel.Result {
	var p struct {
		NotebookID       string `json:"notebookId"`
		ParentNotebookID string `json:"parentNotebookId"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	return (Notebook{c.BaseController}).MoveNotebook(p.NotebookID, p.ParentNotebookID)
}

func (c Api2) Groups() revel.Result { return (Web{c.BaseController}).Groups() }

func (c Api2) Attachments() revel.Result {
	var p struct {
		NoteID string `json:"noteId"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	re := info.NewRe()
	re.Ok = true
	re.List = attachService.ListAttachs(p.NoteID, c.GetUserId())
	return c.RenderJSON(re)
}

func (c Api2) UploadAttachment() revel.Result {
	return (Attach{c.BaseController}).UploadAttach(c.Params.Form.Get("noteId"))
}

func (c Api2) UploadAvatar() revel.Result {
	fileController := File{c.BaseController}
	re := fileController.uploadImage("logo", "")
	if re.Ok {
		re.Ok = userService.UpdateAvatar(c.GetUserId(), re.Id)
		if re.Ok {
			c.UpdateSession("Logo", re.Id)
		} else {
			re.Msg = "avatarUpdateFailed"
		}
	}
	if !re.Ok {
		revel.AppLog.Warn("Avatar upload failed", "userId", c.GetUserId(), "message", re.Msg)
	}
	return c.RenderJSON(re)
}

func (c Api2) DeleteAttachment() revel.Result {
	var p struct {
		AttachID string `json:"attachId"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	return (Attach{c.BaseController}).DeleteAttach(p.AttachID)
}

func (c Api2) DownloadAttachment(attachId string) revel.Result {
	return (Attach{c.BaseController}).Download(attachId)
}

func (c Api2) AdminData() revel.Result {
	var p struct {
		Keywords string `json:"keywords"`
		Page     int    `json:"page"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	return (Web{c.BaseController}).AdminData(p.Keywords, p.Page)
}

func (c Api2) Notes() revel.Result {
	var p struct {
		NotebookID string `json:"notebookId"`
		Key        string `json:"key"`
		Tag        string `json:"tag"`
		Sort       string `json:"sort"`
		Trash      bool   `json:"trash"`
		Starred    bool   `json:"starred"`
		Page       int    `json:"page"`
		PageSize   int    `json:"pageSize"`
		IsAsc      bool   `json:"isAsc"`
	}
	_ = c.body(&p)
	if c.Params.Form == nil {
		c.Params.Form = url.Values{}
	}
	c.Params.Form.Set("starred", boolString(p.Starred))
	if p.Page > 0 {
		c.Params.Form.Set("page", intString(p.Page))
		// Revel's Bind/GetPage reads Values, which was computed before this
		// JSON facade ran; changing Form alone repeats page 1 on every request.
		if c.Params.Values == nil {
			c.Params.Values = url.Values{}
		}
		c.Params.Values.Set("page", intString(p.Page))
	}
	if c.Params.Values == nil {
		c.Params.Values = url.Values{}
	}
	c.Params.Values.Set("pageSize", strconv.Itoa(p.PageSize))
	c.Params.Values.Set("isAsc", boolString(p.IsAsc))
	return (Web{c.BaseController}).Notes(p.NotebookID, p.Key, p.Tag, p.Sort, p.Trash)
}

func (c Api2) Star() revel.Result {
	var p struct {
		NoteID  string `json:"noteId"`
		Starred bool   `json:"starred"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	return (Web{c.BaseController}).Star(p.NoteID, p.Starred)
}

func (c Api2) Document() revel.Result {
	var p struct {
		NoteID string `json:"noteId"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	return (Web{c.BaseController}).Document(p.NoteID)
}

func (c Api2) Save() revel.Result {
	var p struct {
		NoteID, NotebookID, OwnerID, Title, Content, Tags string
		IsNew                                             bool  `json:"isNew"`
		IsMarkdown                                        *bool `json:"isMarkdown"`
		Usn                                               int   `json:"usn"`
		BlockExternalMedia                                bool  `json:"blockExternalMedia"`
		CreatedTime, UpdatedTime                          time.Time
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	isMarkdown := false
	if p.IsMarkdown != nil {
		isMarkdown = *p.IsMarkdown
	} else if !p.IsNew && bson.IsObjectIdHex(p.NoteID) {
		// An omitted format must not convert an existing Markdown note to HTML.
		// Explicit false still allows restoring a rich-text history version.
		isMarkdown = noteService.GetNote(p.NoteID, c.GetUserId()).IsMarkdown
	}
	return (Web{c.BaseController}).save(p.NoteID, p.NotebookID, p.OwnerID, p.Title, p.Content, p.Tags, p.IsNew, isMarkdown, p.Usn, p.CreatedTime, p.UpdatedTime, p.BlockExternalMedia)
}

func (c Api2) Restore() revel.Result {
	var p struct {
		NoteID string `json:"noteId"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	return (Web{c.BaseController}).Restore(p.NoteID)
}

// Histories always returns a JSON array. The legacy controller may return
// null when a note has no history; the API2 browser client expects [].
func (c Api2) Histories(noteId string) revel.Result {
	if noteId == "" && len(c.Params.JSON) > 0 {
		var payload struct {
			NoteID string `json:"noteId"`
		}
		if err := c.body(&payload); err != nil {
			return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
		}
		noteId = payload.NoteID
	}
	if !bson.IsObjectIdHex(noteId) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidNote"})
	}
	return c.RenderJSON(api2HistoryArray(noteContentHistoryService.ListHistories(noteId, c.GetUserId())))
}

func api2HistoryArray(histories []info.EachHistory) []info.EachHistory {
	if histories == nil {
		return []info.EachHistory{}
	}
	for i := range histories {
		histories[i].AttachmentRecords = nil
	}
	return histories
}

func (c Api2) RequireSession() revel.Result {
	if c.Request != nil && c.Request.URL != nil && (strings.HasPrefix(c.Request.URL.Path, "/api2/ai/") || strings.HasPrefix(c.Request.URL.Path, "/api2/mcp/") || strings.HasPrefix(c.Request.URL.Path, "/api2/admin/mcp/")) {
		c.Response.Out.Header().Set("Cache-Control", "no-store")
		// The legacy query-token escape hatch must never apply to AI streams,
		// profiles or tasks, whose URLs may be logged or persisted by proxies.
		if c.Params.Values.Get("token") != "" {
			c.Response.Status = 401
			return c.RenderJSON(info.Re{Ok: false, Msg: "NOTLOGIN"})
		}
	}
	// Generic /:controller/:action routes must not bypass API2 method rules.
	if !isAPI2Request(c.Controller) {
		c.Response.Status = 404
		return c.RenderJSON(info.Re{Ok: false, Msg: "notFound"})
	}
	// Login must remain public; Logout is idempotent and may be called after a
	// session has already expired. Bootstrap is also public so the login page
	// can discover login/captcha state.
	if c.MethodName == "Login" || c.MethodName == "TokenLogin" || c.MethodName == "Logout" || c.MethodName == "RequestPasswordReset" || c.MethodName == "ResetPassword" {
		return nil
	}
	userID, _ := AuthenticateAPI2(c.Controller, sessionService)
	// Public does not mean unauthenticated: resolve a valid Bearer token for
	// bootstrap, and explicitly shadow any cookie when it is absent/invalid.
	if c.MethodName == "Bootstrap" {
		return nil
	}
	if userID == "" {
		c.Response.Status = 401
		return c.RenderJSON(info.Re{Ok: false, Msg: "NOTLOGIN"})
	}
	return nil
}

func boolString(v bool) string {
	if v {
		return "true"
	}
	return "false"
}
func intString(v int) string {
	if v <= 0 {
		return ""
	}
	return fmt.Sprintf("%d", v)
}

func (c Api2) RestoreHistory(noteId, historyId string, usn int) revel.Result {
	ok, msg := noteContentHistoryService.Restore(noteId, c.GetUserId(), historyId, usn)
	return c.RenderJSON(info.Re{Ok: ok, Msg: msg})
}

// AdminRole accepts JSON and rechecks authority within the database operation.
func (c Api2) AdminRole() revel.Result {
	if !configService.IsAdmin(c.GetUserId()) {
		c.Response.Status = 403
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	var p struct {
		UserID string `json:"userId"`
		Role   string `json:"role"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	ok, msg := service.UserS.SetRole(c.GetUserId(), p.UserID, p.Role)
	if msg == "noAuth" {
		c.Response.Status = 403
	}
	return c.RenderJSON(info.Re{Ok: ok, Msg: msg})
}

func (c Api2) AdminFlag() revel.Result {
	if !configService.IsAdmin(c.GetUserId()) {
		c.Response.Status = 403
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	var p struct {
		UserID string `json:"userId"`
		Flag   string `json:"flag"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	ok, msg := userService.SetFlag(c.GetUserId(), p.UserID, p.Flag)
	if msg == "noAuth" {
		c.Response.Status = 403
	}
	return c.RenderJSON(info.Re{Ok: ok, Msg: msg})
}

// AdminResendVerification always uses the account's stored current address.
func (c Api2) AdminResendVerification() revel.Result {
	if c.Request.Method != "POST" {
		c.Response.Status = 405
		return c.RenderJSON(info.Re{Ok: false, Msg: "methodNotAllowed"})
	}
	if !configService.IsAdmin(c.GetUserId()) {
		c.Response.Status = 403
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	var p struct {
		UserID string `json:"userId"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	if !bson.IsObjectIdHex(p.UserID) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "userNotExists"})
	}
	user := userService.GetUserInfo(p.UserID)
	if user.UserId == "" {
		return c.RenderJSON(info.Re{Ok: false, Msg: "userNotExists"})
	}
	if !user.Available() {
		return c.RenderJSON(info.Re{Ok: false, Msg: "userDisabled"})
	}
	if user.Verified {
		return c.RenderJSON(info.Re{Ok: false, Msg: "emailAlreadyVerified"})
	}
	if userService.PendingEmail(user) != "" {
		return c.RenderJSON(info.Re{Ok: false, Msg: "emailChangePending"})
	}
	id, err := emailService.QueueVerification(user, user.Email, info.TokenActiveEmail, c.Request.Header.Get("Accept-Language"))
	if err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: err.Error()})
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "TaskId": id, "State": "queued"})
}

// MoveSharedNote changes only the recipient's personal placement.
func (c Api2) MoveSharedNote() revel.Result {
	var p struct {
		NoteID     string `json:"noteId"`
		NotebookID string `json:"notebookId"`
	}
	if err := c.body(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	if err := shareService.PlaceReceivedNote(c.GetUserId(), p.NoteID, p.NotebookID); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: err.Error()})
	}
	return c.RenderJSON(info.Re{Ok: true})
}
