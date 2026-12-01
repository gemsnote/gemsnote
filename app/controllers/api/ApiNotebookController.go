package api

import (
	"strings"

	"github.com/gemsnote/gemsnote/app/info"
	. "github.com/gemsnote/gemsnote/app/lea"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
	//	"io/ioutil"
)

// 笔记本API

type ApiNotebook struct {
	ApiBaseContrller
}

// 从Notebook -> ApiNotebook
func (c ApiNotebook) fixNotebooks(notebooks []info.Notebook) []info.ApiNotebook {
	if notebooks == nil {
		return nil
	}
	apiNotebooks := make([]info.ApiNotebook, len(notebooks))
	for i, notebook := range notebooks {
		apiNotebooks[i] = c.fixNotebook(&notebook)
	}
	return apiNotebooks
}
func (c ApiNotebook) fixNotebook(notebook *info.Notebook) info.ApiNotebook {
	if notebook == nil {
		return info.ApiNotebook{}
	}
	// NumberNotes was added for the versioned API2 contract. Keep the legacy
	// /api response shape unchanged by only populating it for API2 requests;
	// the omitempty JSON tag then suppresses the field for /api clients.
	numberNotes := 0
	if c.Request != nil && strings.HasPrefix(c.Request.URL.Path, "/api2/") {
		numberNotes = notebook.NumberNotes
	}
	return info.ApiNotebook{
		NotebookId:       notebook.NotebookId,
		UserId:           notebook.UserId,
		ParentNotebookId: notebook.ParentNotebookId,
		Seq:              notebook.Seq,
		Title:            notebook.Title,
		NumberNotes:      numberNotes,
		IsPrivate:        notebook.IsPrivate,
		UrlTitle:         notebook.UrlTitle,
		IsBlog:           notebook.IsBlog,
		CreatedTime:      notebook.CreatedTime,
		UpdatedTime:      notebook.UpdatedTime,
		Usn:              notebook.Usn,
		IsDeleted:        notebook.IsDeleted,
	}
}

// 获取同步的笔记本
// [OK]
// > afterUsn的笔记
// 返回 {ChunkHighUsn: 本下最大的usn, 借此可以知道是否还有, Notebooks: []}
func (c ApiNotebook) GetSyncNotebooks(afterUsn, maxEntry int) revel.Result {
	if maxEntry == 0 {
		maxEntry = 100
	}
	notebooks := notebookService.GeSyncNotebooks(c.getUserId(), afterUsn, maxEntry)
	return c.RenderJSON(c.fixNotebooks(notebooks))
}

// 得到用户的所有笔记本
// [OK]
// info.SubNotebooks
func (c ApiNotebook) GetNotebooks() revel.Result {
	notebooks := notebookService.GeSyncNotebooks(c.getUserId(), 0, 99999)
	return c.RenderJSON(c.fixNotebooks(notebooks))
}

// 添加notebook
// [OK]
func (c ApiNotebook) AddNotebook(title, parentNotebookId string, seq int) revel.Result {
	if parentNotebookId != "" && !bson.IsObjectIdHex(parentNotebookId) {
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidParentNotebook"})
	}
	notebook := info.Notebook{NotebookId: bson.NewObjectId(),
		Title:  title,
		Seq:    seq,
		UserId: bson.ObjectIdHex(c.getUserId())}
	if parentNotebookId != "" {
		notebook.ParentNotebookId = bson.ObjectIdHex(parentNotebookId)
	}
	re := info.NewRe()
	re.Ok, notebook = notebookService.AddNotebook(notebook)
	if !re.Ok {
		return c.RenderJSON(re)
	}
	return c.RenderJSON(c.fixNotebook(&notebook))
}

// AddNotebookIdempotent is exclusive to API2. The ObjectId primary key is
// the creation key, so uniqueness also holds across server processes.
func (c ApiNotebook) AddNotebookIdempotent(title, parentNotebookId, clientNotebookId string, seq int) revel.Result {
	if clientNotebookId == "" {
		return c.AddNotebook(title, parentNotebookId, seq)
	}
	if !bson.IsObjectIdHex(clientNotebookId) || (parentNotebookId != "" && !bson.IsObjectIdHex(parentNotebookId)) {
		return c.RenderJSON(info.Re{Msg: "invalidRequest"})
	}
	notebook := info.Notebook{NotebookId: bson.ObjectIdHex(clientNotebookId), UserId: bson.ObjectIdHex(c.getUserId()), Title: title, Seq: seq}
	if parentNotebookId != "" {
		notebook.ParentNotebookId = bson.ObjectIdHex(parentNotebookId)
	}
	ok, msg, notebook := notebookService.AddNotebookIdempotent(notebook)
	if !ok {
		return c.RenderJSON(info.Re{Msg: msg})
	}
	return c.RenderJSON(c.fixNotebook(&notebook))
}

// 修改笔记
// [OK]
func (c ApiNotebook) UpdateNotebook(notebookId, title, parentNotebookId string, seq, usn int) revel.Result {
	re := info.NewApiRe()

	ok, msg, notebook := notebookService.UpdateNotebookApi(c.getUserId(), notebookId, title, parentNotebookId, seq, usn)
	if !ok {
		re.Ok = false
		re.Msg = msg
		return c.RenderJSON(re)
	}
	LogJ(notebook)
	return c.RenderJSON(c.fixNotebook(&notebook))
}

// 删除笔记本
// [OK]
func (c ApiNotebook) DeleteNotebook(notebookId string, usn int, deleteNotes bool) revel.Result {
	re := info.NewApiRe()
	re.Ok, re.Msg = notebookService.DeleteNotebookForce(c.getUserId(), notebookId, usn)
	if deleteNotes && strings.HasPrefix(c.Request.URL.Path, "/api2/") && !re.Ok {
		nb := notebookService.GetNotebookById(notebookId)
		if nb.UserId.Hex() == c.getUserId() && nb.Usn == usn && !nb.IsDeleted {
			re.Ok, re.Msg = notebookService.DeleteNotebookAndNotes(c.getUserId(), notebookId)
		}
	}
	return c.RenderJSON(re)
}
