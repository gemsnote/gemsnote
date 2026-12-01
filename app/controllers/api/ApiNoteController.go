package api

import (
	"github.com/revel/revel"
	//	"encoding/json"
	"context"
	"encoding/json"
	"github.com/gemsnote/gemsnote/app/controllers"
	"github.com/gemsnote/gemsnote/app/info"
	. "github.com/gemsnote/gemsnote/app/lea"
	"github.com/gemsnote/gemsnote/app/service"
	"gopkg.in/mgo.v2/bson"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
	//	"github.com/gemsnote/gemsnote/app/types"
	//	"io/ioutil"
	//	"fmt"
	//	"bytes"
	//	"os"
)

// 笔记API

type ApiNote struct {
	ApiBaseContrller
}

// Existing API2 clients may supply a historical time. Omission requests a
// single server-assigned time shared by metadata, body and response.
func api2ModificationTime(path string, supplied, now time.Time) time.Time {
	if strings.HasPrefix(path, "/api2/") {
		// Match the existing service's second-resolution, local-wall-time
		// normalization so the response contains the exact persisted value.
		if !supplied.IsZero() {
			local := ToLocalTime(supplied)
			if IsValidTime(local) {
				return local
			}
		}
		return now.In(time.Local).Truncate(time.Second)
	}
	return supplied
}

func (c ApiNote) normalizeModificationTime(note *info.ApiNote) {
	if c.Request != nil {
		note.UpdatedTime = api2ModificationTime(c.Request.URL.Path, note.UpdatedTime, time.Now())
	}
}

// 获取同步的笔记
// > afterUsn的笔记
// 无Desc, Abstract, 有Files
/*
  {
    "NoteId": "55195fa199c37b79be000005",
    "NotebookId": "55195fa199c37b79be000002",
    "UserId": "55195fa199c37b79be000001",
    "Title": "Gemsnote语法Gemsnote语法Gemsnote语法Gemsnote语法Gemsnote语法",
    "Desc": "",
    "Tags": null,
    "Abstract": "",
    "Content": "",
    "IsMarkdown": true,
    "IsBlog": false,
    "IsTrash": false,
    "Usn": 5,
    "Files": [],
    "CreatedTime": "2015-03-30T22:37:21.695+08:00",
    "UpdatedTime": "2015-03-30T22:37:21.724+08:00",
    "PublicTime": "2015-03-30T22:37:21.695+08:00"
  }
*/
func (c ApiNote) GetSyncNotes(afterUsn, maxEntry int) revel.Result {
	if maxEntry == 0 {
		maxEntry = 100
	}
	notes := noteService.GetSyncNotes(c.getUserId(), afterUsn, maxEntry)
	return c.RenderJSON(c.notesPayload(notes))
}

// GetSyncNotesWithContent is the API2 fresh-cache endpoint. It avoids one
// HTTP round trip per note by returning a bounded metadata/content page.
func (c ApiNote) GetSyncNotesWithContent(afterUsn, maxEntry int) revel.Result {
	if maxEntry <= 0 || maxEntry > 50 {
		maxEntry = 50
	}
	userID := c.getUserId()
	notes := noteService.GetSyncNotesWithContent(userID, afterUsn, maxEntry)
	return syncSnapshotResult{data: c.notesPayload(notes)}
}

// GetNoteContents returns an owner-scoped body/version snapshot for requested IDs.
func (c ApiNote) GetNoteContents() revel.Result {
	var p struct {
		NoteIDs []string `json:"noteIds"`
	}
	if err := c.Params.BindJSON(&p); err != nil {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	if len(p.NoteIDs) == 0 || len(p.NoteIDs) > 20 {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidNoteId"})
	}
	notes, err := noteService.GetNoteContents(c.getUserId(), p.NoteIDs)
	if err != nil {
		if err.Error() == "noteContentUnavailable" {
			c.Response.Status = 503
		}
		return c.RenderJSON(info.Re{Ok: false, Msg: err.Error()})
	}
	// Multi-note batches are capped at 8 MiB uncompressed. One oversized note
	// is allowed alone so valid large notes are not silently dropped.
	if len(notes) > 1 {
		size := 2
		for _, note := range notes {
			data, err := json.Marshal(c.notePayload(note))
			if err != nil {
				return c.RenderJSON(info.Re{Ok: false, Msg: "invalidResponse"})
			}
			size += len(data) + 1
			if size > 8*1024*1024 {
				c.Response.Status = 413
				return c.RenderJSON(info.Re{Ok: false, Msg: "noteBatchTooLarge"})
			}
		}
	}
	return syncSnapshotResult{data: c.notesPayload(notes)}
}

// 得到笔记本下的笔记
// [OK]
func (c ApiNote) GetNotes(notebookId string) revel.Result {
	if notebookId != "" && !bson.IsObjectIdHex(notebookId) {
		re := info.NewApiRe()
		re.Msg = "notebookIdInvalid"
		return c.RenderJSON(re)
	}
	_, notes := noteService.ListNotes(c.getUserId(), notebookId, false, c.GetPage(), pageSize, defaultSortField, false, false)
	return c.RenderJSON(c.notesPayload(noteService.ToApiNotes(notes)))
}

// 得到trash
// [OK]
func (c ApiNote) GetTrashNotes() revel.Result {
	_, notes := noteService.ListNotes(c.getUserId(), "", true, c.GetPage(), pageSize, defaultSortField, false, false)
	return c.RenderJSON(c.notesPayload(noteService.ToApiNotes(notes)))

}

// get Note
// [OK]
/*
{
  "NoteId": "550c0bee2ec82a2eb5000000",
  "NotebookId": "54a1676399c37b1c77000004",
  "UserId": "54a1676399c37b1c77000002",
  "Title": "asdfadsf--=",
  "Desc": "",
  "Tags": [
  ],
  "Abstract": "",
  "Content": "",
  "IsMarkdown": false,
  "IsBlog": false,
  "IsTrash": false,
  "Usn": 8,
  "Files": [
    {
      "FileId": "551975d599c37b970f000000",
      "LocalFileId": "",
      "Type": "",
      "Title": "",
      "HasBody": false,
      "IsAttach": false
    },
    {
      "FileId": "551975de99c37b970f000001",
      "LocalFileId": "",
      "Type": "doc",
      "Title": "李铁-print-en.doc",
      "HasBody": false,
      "IsAttach": true
    },
    {
      "FileId": "551975de99c37b970f000002",
      "LocalFileId": "",
      "Type": "doc",
      "Title": "李铁-print.doc",
      "HasBody": false,
      "IsAttach": true
    }
  ],
  "CreatedTime": "2015-03-20T20:00:52.463+08:00",
  "UpdatedTime": "2015-03-31T00:12:44.967+08:00",
  "PublicTime": "2015-03-20T20:00:52.463+08:00"
}
*/
func (c ApiNote) GetNote(noteId string) revel.Result {
	if !bson.IsObjectIdHex(noteId) {
		re := info.NewApiRe()
		re.Msg = "noteIdInvalid"
		return c.RenderJSON(re)
	}

	note := noteService.GetNote(noteId, c.getUserId())
	if note.NoteId == "" {
		re := info.NewApiRe()
		re.Msg = "notExists"
		return c.RenderJSON(re)
	}
	apiNotes := noteService.ToApiNotes([]info.Note{note})
	return c.renderNote(apiNotes[0])
}

// 得到note和内容
// [OK]
func (c ApiNote) GetNoteAndContent(noteId string) revel.Result {
	noteAndContent := noteService.GetNoteAndContent(noteId, c.getUserId())

	apiNotes := noteService.ToApiNotes([]info.Note{noteAndContent.Note})
	apiNote := apiNotes[0]
	apiNote.Content = noteService.FixContent(noteAndContent.Content, noteAndContent.IsMarkdown)
	return c.RenderJSON(apiNote)
}

// content里的image, attach链接是
// https://gemsnote.com/api/file/getImage?fileId=xx
// https://gemsnote.com/api/file/getAttach?fileId=xx
// 将fileId=映射成ServerFileId, 这里的fileId可能是本地的FileId
func (c ApiNote) fixPostNotecontent(noteOrContent *info.ApiNote) {
	if noteOrContent.Content == "" {
		return
	}

	files := noteOrContent.Files
	if files != nil && len(files) > 0 {
		for _, file := range files {
			if file.LocalFileId != "" {
				LogJ(file)
				if !file.IsAttach {
					// <img src="https://"
					// ![](http://demo.gemsnote.top/api/file/getImage?fileId=5863219465b68e4fd5000001)
					reg, _ := regexp.Compile(`https*://[^/]*?/api(?:2)?/file/getImage\?fileId=` + file.LocalFileId)
					// Log(reg)
					noteOrContent.Content = reg.ReplaceAllString(noteOrContent.Content, `/api2/file/getImage?fileId=`+file.FileId)

					// // "http://a.com/api/file/getImage?fileId=localId" => /api/file/getImage?fileId=serverId
					// noteOrContent.Content = strings.Replace(noteOrContent.Content,
					// 	baseUrl + "/api/file/getImage?fileId="+file.LocalFileId,
					// 	"/api/file/getImage?fileId="+file.FileId, -1)
				} else {
					reg, _ := regexp.Compile(`https*://[^/]*?/api(?:2)?/file/getAttach\?fileId=` + file.LocalFileId)
					// Log(reg)
					noteOrContent.Content = reg.ReplaceAllString(noteOrContent.Content, `/api2/file/getAttach?fileId=`+file.FileId)
					/*
						noteOrContent.Content = strings.Replace(noteOrContent.Content,
							baseUrl + "/api/file/getAttach?fileId="+file.LocalFileId,
							"/api/file/getAttach?fileId="+file.FileId, -1)
					*/
				}
			}
		}
	}
}

// 得到内容
func (c ApiNote) GetNoteContent(noteId string) revel.Result {
	userId := c.getUserId()
	note := noteService.GetNote(noteId, userId)
	//	re := info.NewRe()
	noteContent := noteService.GetNoteContent(noteId, userId)
	if noteContent.Content != "" {
		noteContent.Content = noteService.FixContent(noteContent.Content, note.IsMarkdown)
	}

	apiNoteContent := info.ApiNoteContent{
		NoteId:  noteContent.NoteId,
		UserId:  noteContent.UserId,
		Content: noteContent.Content,
	}

	if c.isAPI2() {
		return c.RenderJSON(struct {
			info.ApiNoteContent
			BlockExternalMedia bool
		}{apiNoteContent, note.BlockExternalMedia})
	}
	return c.RenderJSON(apiNoteContent)
}

// 添加笔记
// [OK]
func (c ApiNote) AddNote(noteOrContent info.ApiNote) revel.Result {
	unlock := service.BeginNoteContentMutation()
	defer unlock()

	preserveTimes := c.Request != nil && strings.HasPrefix(c.Request.URL.Path, "/api2/") && !noteOrContent.UpdatedTime.IsZero()
	if c.Request != nil && strings.HasPrefix(c.Request.URL.Path, "/api2/") && !noteOrContent.CreatedTime.IsZero() {
		noteOrContent.CreatedTime = noteOrContent.CreatedTime.In(time.Local)
	}
	if !preserveTimes {
		c.normalizeModificationTime(&noteOrContent)
	}
	userId := bson.ObjectIdHex(c.getUserId())
	re := info.NewRe()
	myUserId := userId
	// 为共享新建?
	/*
		if noteOrContent.FromUserId != "" {
			userId = bson.ObjectIdHex(noteOrContent.FromUserId)
		}
	*/
	//	Log(noteOrContent.Title)
	//		LogJ(noteOrContent)

	/*
		LogJ(c.Params)
		for name, _ := range c.Params.Files {
			Log(name)
			file, _, _ := c.Request.FormFile(name)
			LogJ(file)
		}
	*/
	//	return c.RenderJSON(re)
	if noteOrContent.NotebookId == "" || !bson.IsObjectIdHex(noteOrContent.NotebookId) {
		re.Msg = "notebookIdNotExists"
		return c.RenderJSON(re)
	}
	// Files are uploaded before the new note is inserted, so validate the
	// target notebook before any upload can write to disk.
	notebook := notebookService.GetNotebookById(noteOrContent.NotebookId)
	if notebook.NotebookId == "" || (notebook.UserId.Hex() != c.getUserId() &&
		!shareService.HasUpdateNotebookPerm(notebook.UserId.Hex(), c.getUserId(), noteOrContent.NotebookId)) {
		re.Msg = "noPermission"
		return c.RenderJSON(re)
	}

	noteId := bson.NewObjectId()
	// API2 desktop retries must be idempotent. A timeout can happen after the
	// server commits the note but before the client receives the response. Use
	// the stable local note ID when supplied so retrying returns the same note
	// instead of creating a duplicate.
	if noteOrContent.ClientNoteId != "" && bson.IsObjectIdHex(noteOrContent.ClientNoteId) {
		noteId = bson.ObjectIdHex(noteOrContent.ClientNoteId)
		if existing := noteService.GetNoteById(noteOrContent.ClientNoteId); existing.NoteId != "" {
			if existing.UserId.Hex() != c.getUserId() {
				re.Msg = "noPermission"
				return c.RenderJSON(re)
			}
			noteOrContent.NoteId = existing.NoteId.Hex()
			noteOrContent.NotebookId = existing.NotebookId.Hex()
			noteOrContent.UserId = existing.UserId.Hex()
			noteOrContent.Usn = existing.Usn
			noteOrContent.BlockExternalMedia = existing.BlockExternalMedia
			noteOrContent.CreatedTime = existing.CreatedTime
			noteOrContent.UpdatedTime = existing.UpdatedTime
			noteOrContent.Content = ""
			noteOrContent.Abstract = ""
			return c.renderNote(noteOrContent)
		}
	}
	// TODO 先上传图片/附件, 如果不成功, 则返回false
	//
	attachNum := 0
	if noteOrContent.Files != nil && len(noteOrContent.Files) > 0 {
		for i, file := range noteOrContent.Files {
			if file.HasBody {
				if file.LocalFileId != "" {
					// FileDatas[54c7ae27d98d0329dd000000]
					ok, msg, fileId := c.upload("FileDatas["+file.LocalFileId+"]", noteId.Hex(), file.IsAttach)

					if !ok {
						re.Ok = false
						if msg != "" {
							Log(msg)
							Log(file.LocalFileId)
							re.Msg = "fileUploadError"
						}
						// 报不是图片的错误没关系, 证明客户端传来非图片的数据
						if msg != "notImage" {
							return c.RenderJSON(re)
						}
					} else {
						// 建立映射
						file.FileId = fileId
						noteOrContent.Files[i] = file

						if file.IsAttach {
							attachNum++
						}
					}
				} else {
					return c.RenderJSON(re)
				}
			}
		}
	}

	c.fixPostNotecontent(&noteOrContent)

	//	Log("Add")
	//	LogJ(noteOrContent)

	//	return c.RenderJSON(re)

	note := info.Note{UserId: userId,
		NoteId:     noteId,
		NotebookId: bson.ObjectIdHex(noteOrContent.NotebookId),
		Title:      noteOrContent.Title,
		Tags:       noteOrContent.Tags,
		Desc:       noteOrContent.Desc,
		//		ImgSrc:     noteOrContent.ImgSrc,
		IsBlog:             noteOrContent.IsBlog,
		IsStar:             noteOrContent.IsStar,
		IsPrivate:          noteOrContent.IsPrivate,
		IsMarkdown:         noteOrContent.IsMarkdown,
		BlockExternalMedia: c.requestedMediaPolicy(),
		AttachNum:          attachNum,
		CreatedTime:        noteOrContent.CreatedTime,
		UpdatedTime:        noteOrContent.UpdatedTime,
	}
	noteContent := info.NoteContent{NoteId: note.NoteId,
		UserId:      userId,
		IsBlog:      note.IsBlog,
		Content:     noteOrContent.Content,
		Abstract:    noteOrContent.Abstract,
		CreatedTime: noteOrContent.CreatedTime,
		UpdatedTime: noteOrContent.UpdatedTime,
	}

	// 通过内容得到Desc, abstract
	if noteOrContent.Abstract == "" {
		note.Desc = SubStringHTMLToRaw(noteContent.Content, 200)
		noteContent.Abstract = SubStringHTML(noteContent.Content, 200, "")
	} else {
		note.Desc = SubStringHTMLToRaw(noteContent.Abstract, 200)
	}

	note = noteService.AddNoteAndContentApi(note, noteContent, myUserId, preserveTimes)

	if note.NoteId == "" {
		re.Ok = false
		return c.RenderJSON(re)
	}

	// 添加需要返回的
	noteOrContent.NoteId = note.NoteId.Hex()
	noteOrContent.Usn = note.Usn
	noteOrContent.CreatedTime = note.CreatedTime
	noteOrContent.UpdatedTime = note.UpdatedTime
	noteOrContent.UserId = c.getUserId()
	noteOrContent.BlockExternalMedia = note.BlockExternalMedia || c.requestedMediaPolicy()
	noteOrContent.IsMarkdown = note.IsMarkdown
	noteOrContent.BlockExternalMedia = note.BlockExternalMedia
	// 删除一些不要返回的, 删除Desc?
	noteOrContent.Content = ""
	noteOrContent.Abstract = ""
	//	apiNote := info.NoteToApiNote(note, noteOrContent.Files)
	return c.renderNote(noteOrContent)
}

// 更新笔记
// [OK]
func (c ApiNote) UpdateNote(noteOrContent info.ApiNote) revel.Result {
	unlock := service.BeginNoteContentMutation()
	defer unlock()

	service.HistoryMutationMutex.Lock()
	defer service.HistoryMutationMutex.Unlock()
	c.normalizeModificationTime(&noteOrContent)
	re := info.NewReUpdate()

	noteUpdate := bson.M{}
	needUpdateNote := false
	if c.requestedMediaPolicy() {
		noteUpdate["BlockExternalMedia"] = true
		needUpdateNote = true
	}

	noteId := noteOrContent.NoteId

	if noteOrContent.NoteId == "" {
		re.Msg = "noteIdNotExists"
		return c.RenderJSON(re)
	}

	if noteOrContent.Usn <= 0 {
		re.Msg = "usnNotExists"
		return c.RenderJSON(re)
	}

	//	Log("_____________")
	//	LogJ(noteOrContent)
	/*
		LogJ(c.Params.Files)
		LogJ(c.Request.Header)
		LogJ(c.Params.Values)
	*/

	// 先判断USN的问题, 因为很可能添加完附件后, 会有USN冲突, 这时附件就添错了
	userId := c.getUserId()
	note := noteService.GetNote(noteId, userId)
	if note.NoteId == "" {
		re.Msg = "notExists"
		return c.RenderJSON(re)
	}
	if note.Usn != noteOrContent.Usn {
		re.Msg = "conflict"
		Log("conflict")
		return c.RenderJSON(re)
	}
	originalContent := noteService.GetNoteContent(noteId, userId)
	if originalContent.NoteId == "" || noteService.GetNote(noteId, userId).Usn != note.Usn {
		re.Msg = "conflict"
		return c.RenderJSON(re)
	}
	if !noteContentHistoryService.SnapshotCurrent(noteId, userId) {
		re.Msg = "historySaveFailed"
		return c.RenderJSON(re)
	}
	Log("没有冲突")

	// 如果传了files
	// TODO 测试
	/*
		for key, v := range c.Params.Values {
			Log(key)
			Log(v)
		}
	*/
	//	Log(c.Has("Files[0]"))
	if c.Has("Files[0][LocalFileId]") {
		//		LogJ(c.Params.Files)
		if noteOrContent.Files != nil && len(noteOrContent.Files) > 0 {
			for i, file := range noteOrContent.Files {
				if file.HasBody {
					if file.LocalFileId != "" {
						// FileDatas[54c7ae27d98d0329dd000000]
						ok, msg, fileId := c.upload("FileDatas["+file.LocalFileId+"]", noteId, file.IsAttach)
						if !ok {
							Log("upload file error")
							re.Ok = false
							if msg == "" {
								re.Msg = "fileUploadError"
							} else {
								re.Msg = msg
							}
							return c.RenderJSON(re)
						} else {
							// 建立映射
							file.FileId = fileId
							noteOrContent.Files[i] = file
						}
					} else {
						return c.RenderJSON(re)
					}
				}
			}
		}

		//		Log("after upload")
		//		LogJ(noteOrContent.Files)

	}

	// 移到外面来, 删除最后一个file时也要处理, 不然总删不掉
	// 附件问题, 根据Files, 有些要删除的, 只留下这些
	attachService.UpdateOrDeleteAttachApi(noteId, userId, noteOrContent.Files)
	latest := noteService.GetNote(noteId, userId)
	latestContent := noteService.GetNoteContent(noteId, userId)
	if latest.NoteId == "" || latestContent.NoteId == "" ||
		noteService.GetNote(noteId, userId).Usn != latest.Usn ||
		!service.SameNoteApartFromAttachments(note, latest) || originalContent.Content != latestContent.Content {
		re.Msg = "conflict"
		return c.RenderJSON(re)
	}
	expectedContentUSN := latest.Usn

	// Desc前台传来
	if c.Has("Desc") {
		needUpdateNote = true
		noteUpdate["Desc"] = noteOrContent.Desc
	}
	/*
		if c.Has("ImgSrc") {
			needUpdateNote = true
			noteUpdate["ImgSrc"] = noteOrContent.ImgSrc
		}
	*/
	if c.Has("Title") {
		needUpdateNote = true
		noteUpdate["Title"] = noteOrContent.Title
	}
	if c.Has("IsTrash") {
		needUpdateNote = true
		noteUpdate["IsTrash"] = noteOrContent.IsTrash
	}
	if c.Has("IsStar") {
		needUpdateNote = true
		noteUpdate["IsStar"] = noteOrContent.IsStar
	}

	// 是否是博客
	if c.Has("IsBlog") {
		needUpdateNote = true
		noteUpdate["IsBlog"] = noteOrContent.IsBlog
	}
	/*
		Log(c.Has("tags[0]"))
		Log(c.Has("Tags[]"))
		for key, v := range c.Params.Values {
			Log(key)
			Log(v)
		}
	*/

	if c.Has("Tags[0]") || (c.Has("ClearTags") && noteOrContent.ClearTags) {
		needUpdateNote = true
		if noteOrContent.ClearTags {
			noteUpdate["Tags"] = []string{}
		} else {
			noteUpdate["Tags"] = noteOrContent.Tags
		}
	}

	if c.Has("IsMarkdown") {
		needUpdateNote = true
		noteUpdate["IsMarkdown"] = noteOrContent.IsMarkdown
	}

	if c.Has("NotebookId") {
		if bson.IsObjectIdHex(noteOrContent.NotebookId) {
			needUpdateNote = true
			noteUpdate["NotebookId"] = bson.ObjectIdHex(noteOrContent.NotebookId)
		}
	}
	if c.Has("CreatedTime") && IsValidTime(noteOrContent.CreatedTime) {
		needUpdateNote = true
		noteUpdate["CreatedTime"] = noteOrContent.CreatedTime
	}

	if c.Has("Content") {
		// 通过内容得到Desc, 如果有Abstract, 则用Abstract生成Desc
		if noteOrContent.Abstract == "" {
			noteUpdate["Desc"] = SubStringHTMLToRaw(noteOrContent.Content, 200)
		} else {
			noteUpdate["Desc"] = SubStringHTMLToRaw(noteOrContent.Abstract, 200)
		}
	}

	noteUpdate["UpdatedTime"] = noteOrContent.UpdatedTime
	// A body-only API2 write must advance the note's timestamp as well as
	// the content row. Keep the legacy /api path unchanged.
	if c.Request != nil && strings.HasPrefix(c.Request.URL.Path, "/api2/") && c.Has("Content") {
		needUpdateNote = true
	}

	afterNoteUsn := 0
	noteOk := false
	noteMsg := ""
	if needUpdateNote {
		noteOk, noteMsg, afterNoteUsn = noteService.UpdateNote(c.getUserId(), noteOrContent.NoteId, noteUpdate, latest.Usn)
		if !noteOk {
			re.Ok = false
			re.Msg = noteMsg
			return c.RenderJSON(re)
		}
		expectedContentUSN = afterNoteUsn
	}

	//-------------
	afterContentUsn := 0
	contentOk := false
	contentMsg := ""
	if c.Has("Content") {
		// 把fileId替换下
		c.fixPostNotecontent(&noteOrContent)
		// 如果传了Abstract就用之
		if noteOrContent.Abstract == "" {
			noteOrContent.Abstract = SubStringHTML(noteOrContent.Content, 200, "")
		}

		//		Log("--------> afte fixed")
		//		Log(noteOrContent.Content)
		contentOk, contentMsg, afterContentUsn = noteService.UpdateNoteContent(c.getUserId(),
			noteOrContent.NoteId,
			noteOrContent.Content,
			noteOrContent.Abstract,
			needUpdateNote,
			expectedContentUSN,
			noteOrContent.UpdatedTime)
	}

	if c.Has("Content") {
		re.Ok, re.Msg, re.Usn = contentOk, contentMsg, afterContentUsn
	} else if needUpdateNote {
		re.Ok = noteOk
		re.Msg = noteMsg
		re.Usn = afterNoteUsn
	} else {
		re.Ok = contentOk
		re.Msg = contentMsg
		re.Usn = afterContentUsn
	}

	if !re.Ok {
		return c.RenderJSON(re)
	}

	noteOrContent.Content = ""
	noteOrContent.Usn = re.Usn
	if c.Request == nil || !strings.HasPrefix(c.Request.URL.Path, "/api2/") {
		noteOrContent.UpdatedTime = time.Now()
	}

	//	Log("after upload")
	//	LogJ(noteOrContent.Files)
	noteOrContent.UserId = c.getUserId()
	noteOrContent.BlockExternalMedia = note.BlockExternalMedia || c.requestedMediaPolicy()

	return c.renderNote(noteOrContent)
}

// 删除trash
func (c ApiNote) DeleteTrash(noteId string, usn int) revel.Result {
	re := info.NewReUpdate()
	re.Ok, re.Msg, re.Usn = trashService.DeleteTrashApi(noteId, c.getUserId(), usn)
	return c.RenderJSON(re)
}

// 历史版本(元数据, 不含Content, 全文通过 GetHistoryContent 按HistoryId获取)
func (c ApiNote) GetHistories(noteId string) revel.Result {
	re := info.NewRe()
	if !bson.IsObjectIdHex(noteId) {
		re.Msg = "noteIdInvalid"
		return c.RenderJSON(re)
	}
	// History belongs to the note owner.  In particular, do not expose the
	// owner's history to users who merely have a shared-note permission.
	if note := noteService.GetNoteByIdAndUserId(noteId, c.getUserId()); note.NoteId == "" {
		re.Msg = "noteNotExists"
		return c.RenderJSON(re)
	}

	histories := noteContentHistoryService.ListHistories(noteId, c.getUserId())
	metas := make([]info.HistoryMeta, len(histories))
	for i, each := range histories {
		metas[i] = info.HistoryMeta{
			Index:         i,
			HistoryId:     each.HistoryId.Hex(),
			UpdatedUserId: each.UpdatedUserId.Hex(),
			UpdatedTime:   each.UpdatedTime,
			IsMarkdown:    each.IsMarkdown,
			Files:         each.Files,
			FilesComplete: each.FilesComplete,
		}
	}
	re.Ok = true
	re.Item = metas
	return c.RenderJSON(re)
}

// 历史版本全文
func (c ApiNote) GetHistoryContent(noteId, historyId string, index int) revel.Result {
	re := info.NewRe()
	if !bson.IsObjectIdHex(noteId) {
		re.Msg = "noteIdInvalid"
		return c.RenderJSON(re)
	}
	if note := noteService.GetNoteByIdAndUserId(noteId, c.getUserId()); note.NoteId == "" {
		re.Msg = "noteNotExists"
		return c.RenderJSON(re)
	}

	var history info.EachHistory
	var found bool
	if historyId != "" {
		history, found = noteContentHistoryService.GetHistoryByID(noteId, c.getUserId(), historyId)
	} else {
		histories := noteContentHistoryService.ListHistories(noteId, c.getUserId())
		if index >= 0 && index < len(histories) {
			history, found = histories[index], true
		}
	}
	if !found {
		re.Msg = "historyNotFound"
		return c.RenderJSON(re)
	}
	re.Ok = true
	history.AttachmentRecords = nil
	re.Item = history
	return c.RenderJSON(re)
}

// 0.2 新增
// 导出成PDF
func (c ApiNote) ExportPdf(noteId string) revel.Result {
	re := info.NewApiRe()
	userId := c.getUserId()
	if noteId == "" {
		re.Msg = "noteNotExists"
		return c.RenderJSON(re)
	}

	note := noteService.GetNoteById(noteId)
	if note.NoteId == "" || note.IsTrash || note.IsDeleted {
		re.Msg = "noteNotExists"
		return c.RenderJSON(re)
	}

	noteUserId := note.UserId.Hex()
	// 是否有权限
	if noteUserId != userId {
		// 是否是有权限协作的
		if !shareService.HasReadPerm(noteUserId, userId, noteId) {
			re.Msg = "noteNotExists"
			return c.RenderJSON(re)
		}
	}

	// path 判断是否需要重新生成之
	guid := NewGuid()
	fileUrlPath := "files/export_pdf"
	dir := revel.BasePath + "/" + fileUrlPath
	if !MkdirAll(dir) {
		re.Msg = "noDir"
		return c.RenderJSON(re)
	}
	filename := guid + ".pdf"
	path := dir + "/" + filename

	appKey := PDFToken(controllers.PDFSecret(), noteId, time.Now())
	if appKey == "" {
		return c.RenderText("exportUnavailable")
	}

	// 生成之
	binPath := configService.GetGlobalStringConfig("exportPdfBinPath")
	// 默认路径
	if binPath == "" {
		binPath = "/usr/local/bin/wkhtmltopdf"
	}

	renderURL := configService.GetSiteUrl() + "/note/toPdf?" + url.Values{"noteId": {noteId}, "appKey": {appKey}}.Encode()
	args := PDFRenderArgs(note.IsMarkdown)
	args = append(args, renderURL, path)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, args...)

	_, err := cmd.Output()
	if err != nil {
		revel.AppLog.Error("pdf render failed", "noteId", noteId, "error", err)
		os.Remove(path)
		re.Msg = "sysError"
		return c.RenderJSON(re)
	}
	file, err := os.Open(path)
	if err != nil {
		revel.AppLog.Error("pdf output unreadable", "noteId", noteId, "error", err)
		os.Remove(path)
		re.Msg = "sysError"
		return c.RenderJSON(re)
	}
	// Unlink now so the rendered note does not persist on disk.
	defer func() {
		if removeErr := os.Remove(path); removeErr != nil {
			revel.AppLog.Warn("pdf temp file cleanup failed", "noteId", noteId, "error", removeErr)
		}
	}()

	filenameReturn := note.Title
	filenameReturn = FixFilename(filenameReturn)
	if filenameReturn == "" {
		filenameReturn = "Untitled.pdf"
	} else {
		filenameReturn += ".pdf"
	}
	return c.RenderBinary(file, filenameReturn, revel.Attachment, time.Now()) // revel.Attachment
}

func (c ApiNote) RestoreHistory(noteId, historyId string, usn int) revel.Result {
	ok, msg := noteContentHistoryService.Restore(noteId, c.getUserId(), historyId, usn)
	return c.RenderJSON(info.Re{Ok: ok, Msg: msg})
}
