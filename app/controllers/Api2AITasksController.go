package controllers

import (
	"context"
	"time"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/app/service"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/revel/revel"
)

func (c Api2) AICapabilities() revel.Result {
	return c.RenderJSON(map[string]interface{}{"Ok": true, "AI": service.AICapabilities(), "MCP": service.MCPCapabilities()})
}

func (c Api2) AINewSession() revel.Result {
	var p struct {
		NoteID         string             `json:"noteId"`
		ProfileID      string             `json:"profileId"`
		ProfileVersion int64              `json:"profileVersion"`
		Scope          ai.Scope           `json:"scope"`
		Handoff        *ai.HandoffRequest `json:"handoff"`
	}
	if err := c.body(&p); err != nil {
		c.Response.Status = 400
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	result, err := (ai.Tasks{DB: store.DB, Limits: store.Limits}).NewSession(ctx, c.GetUserId(), p.NoteID, p.ProfileID, p.ProfileVersion, p.Scope, p.Handoff)
	if err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Session": result})
}

func (c Api2) AINotebooks(cursor string) revel.Result {
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	page, err := (ai.Tasks{DB: store.DB, Limits: store.Limits}).AvailableNotebooks(ctx, c.GetUserId(), cursor)
	if err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Items": page.Items, "nextCursor": page.NextCursor, "hasMore": page.HasMore})
}

func (c Api2) AICurrentNote(noteId string) revel.Result {
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	note, err := (ai.Tasks{DB: store.DB, Limits: store.Limits}).CurrentNote(ctx, c.GetUserId(), noteId)
	if err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Note": note, "contentDigest": ai.ContentDigest(note.Content)})
}

func (c Api2) AISharedNotes(cursor string) revel.Result {
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	page, err := (ai.Tasks{DB: store.DB, Limits: store.Limits}).AvailableSharedNotes(ctx, c.GetUserId(), cursor)
	if err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Items": page.Items, "nextCursor": page.NextCursor, "hasMore": page.HasMore})
}

func (c Api2) AISessions(noteId string) revel.Result {
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	result, err := (ai.Tasks{DB: store.DB, Limits: store.Limits}).Sessions(ctx, c.GetUserId(), noteId)
	if err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Sessions": result})
}

func (c Api2) AIClientSessions(noteId string) revel.Result {
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	items, err := (ai.Tasks{DB: store.DB, Limits: store.Limits}).ClientSessions(ctx, c.GetUserId(), noteId)
	if err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Sessions": items})
}
func (c Api2) AISaveClientSession() revel.Result {
	var item ai.ClientSession
	if err := c.body(&item); err != nil {
		c.Response.Status = 400
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if err = (ai.Tasks{DB: store.DB, Limits: store.Limits}).SaveClientSession(ctx, c.GetUserId(), item); err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(info.Re{Ok: true})
}
func (c Api2) AIDeleteClientSession(id string) revel.Result {
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if err = (ai.Tasks{DB: store.DB, Limits: store.Limits}).DeleteClientSession(ctx, c.GetUserId(), id); err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(info.Re{Ok: true})
}

func (c Api2) AIHistory(id string) revel.Result {
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	result, err := (ai.Tasks{DB: store.DB, Limits: store.Limits}).History(ctx, c.GetUserId(), id)
	if err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Runs": result})
}

func (c Api2) AIDeleteSession(id string) revel.Result {
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if err = (ai.Tasks{DB: store.DB, Limits: store.Limits}).DeleteSession(ctx, c.GetUserId(), id); err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(info.Re{Ok: true})
}

func (c Api2) AIStartRun(id string) revel.Result {
	var p ai.StartRequest
	if err := c.body(&p); err != nil {
		c.Response.Status = 400
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	if !service.AIAgentReady() {
		return c.aiError(service.ErrAIUnavailable)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	tasks := ai.Tasks{DB: store.DB, Limits: store.Limits}
	if err = tasks.Sweep(ctx); err != nil {
		return c.aiError(err)
	}
	runID, err := tasks.Start(ctx, c.GetUserId(), id, p)
	if err != nil {
		return c.aiError(err)
	}
	result, err := tasks.Get(ctx, c.GetUserId(), runID)
	if err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Run": result})
}

func (c Api2) AIRun(id string) revel.Result {
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	result, err := (ai.Tasks{DB: store.DB, Limits: store.Limits}).Get(ctx, c.GetUserId(), id)
	if err != nil {
		return c.aiError(err)
	}
	c.Response.Out.Header().Set("Cache-Control", "no-store")
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Run": result})
}

func (c Api2) AICancelRun(id string) revel.Result { return c.aiCancel(id, false) }
func (c Api2) AIRejectRun(id string) revel.Result { return c.aiCancel(id, true) }
func (c Api2) aiCancel(id string, reject bool) revel.Result {
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	result, err := (ai.Tasks{DB: store.DB, Limits: store.Limits}).Cancel(ctx, c.GetUserId(), id, reject)
	if err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Run": result})
}

func (c Api2) AIApproveRun(id string) revel.Result {
	var p struct {
		Digest string `json:"digest"`
	}
	if err := c.body(&p); err != nil {
		c.Response.Status = 400
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()
	// Host is only used to recognize links in an owned note and convert them
	// to relative copied-file URLs. It never controls an outbound request.
	result, err := service.AIApprove(ctx, c.GetUserId(), id, p.Digest, "http://"+c.Request.Host, "https://"+c.Request.Host)
	if err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Run": result})
}

func (c Api2) AIHandoffDraft(id string) revel.Result {
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	result, err := (ai.Tasks{DB: store.DB, Limits: store.Limits}).HandoffDraft(ctx, c.GetUserId(), id)
	if err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Handoff": result})
}
