package controllers

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/app/lea"
	"github.com/gemsnote/gemsnote/app/service"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
)

// Web serves the independent Vue application and its session-based data APIs.
type Web struct{ BaseController }

func (c Web) Page() revel.Result {
	root := revel.Config.StringDefault("frontend.dist", "frontend/dist")
	if !filepath.IsAbs(root) {
		root = filepath.Join(revel.BasePath, root)
	}
	file, err := os.Open(filepath.Join(root, "index.html"))
	if err != nil {
		c.Response.Status = 503
		return c.RenderText("前端尚未构建，请执行 npm ci --prefix frontend && npm run build --prefix frontend")
	}
	c.Response.Out.Header().Set("Cache-Control", "no-cache")
	return c.RenderFile(file, revel.Inline)
}

func (c Web) Bootstrap() revel.Result {
	userId := c.GetUserId()
	if userId == "" || (c.GetApi2Token() == "" && !sessionService.ValidateUserSession(c.Session.ID(), userId)) {
		return c.RenderJSON(map[string]interface{}{"Ok": true, "User": nil, "NeedCaptcha": sessionService.LoginTimesIsOver(c.Session.ID())})
	}
	started := time.Now()
	var sharedTime, tagsTime, navigationTime time.Duration
	defer func() {
		if elapsed := time.Since(started); elapsed >= time.Second {
			lea.Logf("Slow workspace bootstrap: total=%s shared=%s tags=%s navigation=%s", elapsed, sharedTime, tagsTime, navigationTime)
		}
	}()
	notebooks, users := shareService.GetShareNotebooks(userId)
	sharedTime = time.Since(started)
	// A user may share individual notes without sharing a notebook. Expose a
	// synthetic default entry so the Vue navigation can reach those notes too.
	if notebooks == nil {
		notebooks = info.ShareNotebooksByUser{}
	}
	for _, owner := range users {
		key := owner.UserId.Hex()
		if _, ok := notebooks[key]; !ok {
			notebooks[key] = []info.ShareNotebooks{{IsDefault: true, Notebook: info.Notebook{Title: owner.Username}}}
		}
	}
	phase := time.Now()
	tags := tagService.GetUsedTags(userId)
	tagsTime = time.Since(phase)
	starredCount, _ := noteService.ListStarNotes(userId, 1, 1, "UpdatedTime", false)
	currentUser := c.GetUserInfo()
	var profile interface{} = currentUser
	if isAPI2Request(c.Controller) {
		profile = struct {
			info.User
			PendingEmail string
		}{currentUser, userService.PendingEmail(currentUser)}
	}
	var sharing *service.SharingNavigation
	if isAPI2Request(c.Controller) {
		var err error
		phase = time.Now()
		sharing, err = shareService.Navigation(userId)
		navigationTime = time.Since(phase)
		if err != nil {
			return c.RenderJSON(info.Re{Ok: false, Msg: "sharingLoadFailed"})
		}
	}
	response := map[string]interface{}{"Ok": true, "User": profile, "IsAdmin": configService.IsAdmin(c.GetUserId()), "Notebooks": notebookService.GetNotebooks(userId), "TrashNotebooks": notebookService.GetTrashNotebooks(userId), "SharedNotebooks": notebooks, "SharedUsers": users, "Tags": tags, "TotalNotes": noteService.CountNote(userId), "TotalStarred": starredCount, "Version": configService.GetVersion()}
	if sharing != nil {
		response["Sharing"] = sharing
	}
	if isAPI2Request(c.Controller) {
		response["AI"] = service.AICapabilities()
		response["MCP"] = service.MCPCapabilities()
	}
	return c.RenderJSON(response)
}

func (c Web) RequireSession() revel.Result {
	// API2 routes may reuse Web actions, but they authenticate exclusively with
	// the API token contract rather than the browser cookie session.
	if isAPI2Request(c.Controller) {
		AuthenticateAPI2(c.Controller, sessionService)
	}
	if c.MethodName == "Page" || c.MethodName == "Bootstrap" || c.MethodName == "VerifyEmail" {
		return nil
	}
	if c.GetUserId() == "" || (c.GetApi2Token() == "" && !sessionService.ValidateUserSession(c.Session.ID(), c.GetUserId())) {
		c.Response.Status = 401
		return c.RenderJSON(info.Re{Ok: false, Msg: "NOTLOGIN"})
	}
	if !isAPI2Request(c.Controller) && c.Request.Method != "GET" && c.Request.Header.Get("X-Requested-With") != "XMLHttpRequest" {
		c.Response.Status = 403
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidRequest"})
	}
	return nil
}

func (c Web) Notes(notebookId, key, tag, sort string, trash bool) revel.Result {
	if notebookId != "" && !bson.IsObjectIdHex(notebookId) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidNotebook"})
	}
	if sort != "Title" && sort != "CreatedTime" && sort != "UpdatedTime" {
		sort = defaultSortField
	}
	var notes []info.Note
	size := c.noteListPageSize()
	asc := c.Params.Values.Get("isAsc") == "true"
	starred := c.Params.Form.Get("starred") == "true"
	if trash {
		_, notes = noteService.ListNotes(c.GetUserId(), notebookId, true, c.GetPage(), size, sort, asc)
	} else if starred {
		_, notes = noteService.ListStarNotes(c.GetUserId(), c.GetPage(), size, sort, asc)
	} else if key != "" {
		_, notes = noteService.SearchNote(key, c.GetUserId(), c.GetPage(), size, sort, asc)
	} else if tag != "" {
		_, notes = noteService.SearchNoteByTags([]string{tag}, c.GetUserId(), c.GetPage(), size, sort, asc)
	} else {
		_, notes = noteService.ListNotes(c.GetUserId(), notebookId, trash, c.GetPage(), size, sort, asc)
	}
	return c.RenderJSON(notes)
}

func (c Web) Star(noteId string, starred bool) revel.Result {
	if !bson.IsObjectIdHex(noteId) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidNote"})
	}
	note := noteService.GetNoteById(noteId)
	if note.NoteId == "" || note.IsDeleted || note.IsTrash || note.UserId.Hex() != c.GetUserId() {
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	return c.RenderJSON(info.Re{Ok: noteService.SetStar(c.GetUserId(), noteId, starred)})
}

func (c Web) Document(noteId string) revel.Result {
	if !bson.IsObjectIdHex(noteId) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidNote"})
	}
	note := noteService.GetNoteById(noteId)
	if note.NoteId == "" || note.IsDeleted || (note.UserId.Hex() != c.GetUserId() && !shareService.HasReadPerm(note.UserId.Hex(), c.GetUserId(), noteId)) {
		c.Response.Status = 403
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	aiPrivate := noteService.AIPrivate(note)
	if isAPI2Request(c.Controller) && note.UserId.Hex() != c.GetUserId() {
		return c.RenderJSON(map[string]interface{}{"Note": service.PlacedSharedNote{Note: note, IsShared: true}, "Content": noteService.GetNoteContent(noteId, note.UserId.Hex()).Content, "Writable": false, "BlockExternalMedia": note.BlockExternalMedia, "AIPrivate": aiPrivate})
	}
	document := map[string]interface{}{"Note": note, "Content": noteService.GetNoteContent(noteId, note.UserId.Hex()).Content, "Writable": !note.IsTrash && note.UserId.Hex() == c.GetUserId()}
	if isAPI2Request(c.Controller) {
		document["BlockExternalMedia"] = note.BlockExternalMedia
		document["AIPrivate"] = aiPrivate
	}
	return c.RenderJSON(document)
}

func (c Web) Save(noteId, notebookId, ownerId, title, content, tags string, isNew, isMarkdown bool, usn int) revel.Result {
	return c.save(noteId, notebookId, ownerId, title, content, tags, isNew, isMarkdown, usn, time.Time{}, time.Time{})
}

func (c Web) save(noteId, notebookId, ownerId, title, content, tags string, isNew, isMarkdown bool, usn int, createdTime, updatedTime time.Time, mediaPolicy ...bool) revel.Result {
	blockExternalMedia := len(mediaPolicy) > 0 && mediaPolicy[0]
	unlock := service.BeginNoteContentMutation()
	defer unlock()
	if !bson.IsObjectIdHex(noteId) || (isNew && !bson.IsObjectIdHex(notebookId)) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidId"})
	}
	service.HistoryMutationMutex.Lock()
	defer service.HistoryMutationMutex.Unlock()
	tagList := []string{}
	for _, tag := range strings.Split(tags, ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			tagList = append(tagList, tag)
		}
	}
	if isNew {
		if ownerId == "" {
			ownerId = c.GetUserId()
		}
		if ownerId != c.GetUserId() || !bson.IsObjectIdHex(ownerId) || notebookService.GetNotebook(notebookId, ownerId).NotebookId == "" {
			return c.RenderJSON(info.Re{Ok: false, Msg: "invalidNotebook"})
		}
		if noteService.GetNoteById(noteId).NoteId != "" {
			return c.RenderJSON(info.Re{Ok: false, Msg: "conflict"})
		}
		note := info.Note{NoteId: bson.ObjectIdHex(noteId), NotebookId: bson.ObjectIdHex(notebookId), UserId: bson.ObjectIdHex(ownerId), Title: title, Tags: tagList, IsMarkdown: isMarkdown, BlockExternalMedia: blockExternalMedia}
		// Import times represent instants, including their original precision.
		note.CreatedTime, note.UpdatedTime = createdTime.In(time.Local), updatedTime.In(time.Local)
		preserveTimes := !createdTime.IsZero() || !updatedTime.IsZero()
		if preserveTimes {
			if note.CreatedTime.IsZero() {
				note.CreatedTime = note.UpdatedTime
			}
			if note.UpdatedTime.IsZero() {
				note.UpdatedTime = note.CreatedTime
			}
		}
		created := noteService.AddNoteAndContentForController(note, info.NoteContent{NoteId: note.NoteId, UserId: note.UserId, Content: content, CreatedTime: note.CreatedTime, UpdatedTime: note.UpdatedTime}, c.GetUserId(), preserveTimes)
		if created.NoteId == "" {
			return c.RenderJSON(info.Re{Ok: false, Msg: "saveFailed"})
		}
	} else {
		note := noteService.GetNoteById(noteId)
		if note.NoteId == "" || note.IsDeleted || note.IsTrash {
			return c.RenderJSON(info.Re{Ok: false, Msg: "notExists"})
		}
		if note.Usn != usn {
			return c.RenderJSON(info.Re{Ok: false, Msg: "conflict"})
		}
		if !noteContentHistoryService.SnapshotCurrent(noteId, c.GetUserId()) {
			return c.RenderJSON(info.Re{Ok: false, Msg: "historySaveFailed"})
		}
		ok, msg, metadataUSN := noteService.UpdateNoteByUsnWithPolicy(c.GetUserId(), noteId, title, tagList, usn, isMarkdown, blockExternalMedia)
		if !ok {
			return c.RenderJSON(info.Re{Ok: false, Msg: msg})
		}
		ok, msg, _ = noteService.UpdateNoteContent(c.GetUserId(), noteId, content, "", true, metadataUSN, time.Now())
		if !ok {
			return c.RenderJSON(info.Re{Ok: false, Msg: msg})
		}
	}
	// Maintain the current tag index for sync clients as well as the legacy index.
	saved := noteService.GetNoteById(noteId)
	for _, tag := range saved.Tags {
		if strings.TrimSpace(tag) != "" {
			tagService.AddOrUpdateTag(saved.UserId.Hex(), tag)
		}
	}
	return c.Document(noteId)
}

func (c Web) Restore(noteId string) revel.Result {
	if !bson.IsObjectIdHex(noteId) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidNote"})
	}
	note := noteService.GetNote(noteId, c.GetUserId())
	if note.NoteId == "" || !note.IsTrash {
		return c.RenderJSON(info.Re{Ok: false, Msg: "notExists"})
	}
	ok, msg, _ := noteService.UpdateNote(c.GetUserId(), noteId, bson.M{"IsTrash": false}, note.Usn)
	return c.RenderJSON(info.Re{Ok: ok, Msg: msg})
}

func (c Web) Groups() revel.Result {
	return c.RenderJSON(service.GroupS.GetGroupsAndUsers(c.GetUserId()))
}

func (c Web) ShareMembers(noteId string) revel.Result {
	if !bson.IsObjectIdHex(noteId) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidNote"})
	}
	return c.RenderJSON(map[string]interface{}{"Users": shareService.ListNoteShareUserInfo(noteId, c.GetUserId())})
}

func (c Web) EmailChange(email, pwd string, current bool) revel.Result {
	user := c.GetUserInfo()
	kind := info.TokenActiveEmail
	if current {
		email = user.Email
	} else {
		verified, err := authService.Login(user.Email, pwd)
		if err != nil || verified.UserId != user.UserId {
			return c.RenderJSON(info.Re{Ok: false, Msg: "wrongPassword"})
		}
		kind = info.TokenUpdateEmail
	}
	id, err := emailService.QueueVerification(user, email, kind, MailClientIP(c.Controller), c.Request.Header.Get("Accept-Language"))
	if err != nil {
		if errors.Is(err, service.ErrMailDailyLimit) {
			c.Response.Status = 429
		}
		return c.RenderJSON(info.Re{Ok: false, Msg: err.Error()})
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "TaskId": id, "State": "queued", "PendingEmail": userService.PendingEmail(user)})
}
func (c Web) EmailStatus(taskId, userId string) revel.Result {
	owner := c.GetUserId()
	if userId != "" && userId != owner {
		if !c.isAdmin() {
			c.Response.Status = 403
			return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
		}
		owner = userId
	}
	status, err := service.GetMailStatus(owner, taskId)
	if err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: err.Error()})
	}
	return c.RenderJSON(status)
}

func (c Web) VerifyEmail(token string, change bool) revel.Result {
	var ok bool
	var msg, email, resetToken string
	if change {
		ok, msg, email = userService.UpdateEmail(token)
	} else {
		ok, msg, email, resetToken = userService.VerifyEmailForPassword(token)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": ok, "Msg": msg, "Email": email, "ResetToken": resetToken})
}

func (c Web) isAdmin() bool { return configService.IsAdmin(c.GetUserId()) }

var webSettingKeys = []string{
	"siteUrl", "emailHost", "emailPort", "emailUsername", "emailPassword", "emailSSL",
	"uploadImageSize", "uploadAvatarSize", "uploadAttachSize", "exportPdfBinPath",
}

func (c Web) AdminData(keywords string, page int) revel.Result {
	if !c.isAdmin() {
		c.Response.Status = 403
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	if page < 1 {
		page = 1
	}
	_, users := userService.ListUsers(page, 20, "CreatedTime", false, keywords)
	settings := map[string]string{}
	for _, key := range webSettingKeys {
		if key != "emailPassword" {
			settings[key] = configService.GetGlobalStringConfig(key)
		}
	}
	type adminUser struct {
		info.User
		Role         string
		Flag         string
		PendingEmail string
	}
	result := make([]adminUser, 0, len(users))
	for _, user := range users {
		role := info.RoleUser
		if user.Role == info.RoleAdmin {
			role = info.RoleAdmin
		}
		flag := user.Flag
		if flag == "" {
			flag = info.FlagAvailable
		}
		result = append(result, adminUser{user, role, flag, userService.PendingEmail(user)})
	}
	return c.RenderJSON(map[string]interface{}{"Users": result, "Settings": settings})
}

func (c Web) AdminSettings() revel.Result {
	if !c.isAdmin() {
		c.Response.Status = 403
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	for _, key := range webSettingKeys {
		if c.Has(key) {
			value := c.Params.Values.Get(key)
			if key == "emailPassword" && value == "" {
				continue
			}
			if !configService.UpdateGlobalStringConfig(c.GetUserId(), key, value) {
				return c.RenderJSON(info.Re{Ok: false, Msg: "updateFailed"})
			}
		}
	}
	return c.RenderJSON(info.Re{Ok: true})
}

func (c Web) AdminResetPwd(userId, pwd string) revel.Result {
	if !c.isAdmin() {
		c.Response.Status = 403
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	if ok, msg := lea.Vd("password", pwd); !ok {
		return c.RenderJSON(info.Re{Ok: false, Msg: msg})
	}
	ok, msg := userService.ResetPwd(c.GetUserId(), userId, pwd)
	return c.RenderJSON(info.Re{Ok: ok, Msg: msg})
}

func (c Web) AdminRegister(email, username string) revel.Result {
	if !c.isAdmin() {
		c.Response.Status = 403
		return c.RenderJSON(info.Re{Ok: false, Msg: "noAuth"})
	}
	if ok, msg := lea.Vd("email", email); !ok {
		return c.RenderJSON(info.Re{Ok: false, Msg: msg})
	}
	created, msg := authService.CreateInvitedUser(email, username)
	if created.UserId == "" {
		return c.RenderJSON(info.Re{Ok: false, Msg: msg})
	}
	taskID, err := emailService.QueueVerification(created, created.Email, info.TokenActiveEmail, MailClientIP(c.Controller), c.Request.Header.Get("Accept-Language"))
	mailError := ""
	if err != nil {
		mailError = err.Error()
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "UserId": created.UserId.Hex(), "TaskId": taskID, "MailError": mailError})
}

func init() { revel.InterceptMethod(Web.RequireSession, revel.BEFORE) }
