package controllers

import (
	"context"
	"errors"
	"time"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/app/service"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/gemsnote/gemsnote/internal/notefiles"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
)

func (c Api2) aiError(err error) revel.Result {
	msg := "aiOperationFailed"
	c.Response.Status = 500
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		msg = "aiTimeout"
		c.Response.Status = 504
	case errors.Is(err, ai.ErrDailyQuota):
		msg = ai.ErrDailyQuota.Error()
		c.Response.Status = 429
	case errors.Is(err, ai.ErrConcurrency):
		msg = ai.ErrConcurrency.Error()
		c.Response.Status = 429
	case errors.Is(err, ai.ErrRoundQuota):
		msg = ai.ErrRoundQuota.Error()
		c.Response.Status = 429
	case errors.Is(err, ai.ErrContextCapacity):
		msg = ai.ErrContextCapacity.Error()
		c.Response.Status = 422
	case errors.Is(err, ai.ErrCompaction):
		msg = ai.ErrCompaction.Error()
		c.Response.Status = 422
	case errors.Is(err, service.ErrAIUnavailable):
		msg = "aiUnavailable"
		c.Response.Status = 503
	case errors.Is(err, ai.ErrProfile):
		msg = "aiInvalidProfile"
		c.Response.Status = 400
	case errors.Is(err, ai.ErrProxyNotConfigured):
		msg = ai.ErrProxyNotConfigured.Error()
		c.Response.Status = 400
	case errors.Is(err, ai.ErrProxyUnavailable):
		msg = ai.ErrProxyUnavailable.Error()
		c.Response.Status = 502
	case errors.Is(err, ai.ErrEndpoint):
		msg = "aiEndpointNotAllowed"
		c.Response.Status = 400
	case errors.Is(err, ai.ErrConflict):
		msg = "aiProfileConflict"
		c.Response.Status = 409
	case errors.Is(err, ai.ErrHandoffContent):
		msg = "aiHandoffContentRequired"
		c.Response.Status = 400
	case errors.Is(err, ai.ErrContextChanged):
		msg = "aiContextChanged"
		c.Response.Status = 409
	case errors.Is(err, ai.ErrTask):
		msg = "aiInvalidTask"
		c.Response.Status = 400
	case errors.Is(err, ai.ErrClientSession):
		msg = "aiInvalidClientSession"
		c.Response.Status = 400
	case errors.Is(err, ai.ErrTaskConflict):
		msg = "aiTaskConflict"
		c.Response.Status = 409
	case errors.Is(err, ai.ErrNoteChanged):
		msg = "aiNoteChanged"
		c.Response.Status = 409
	case errors.Is(err, ai.ErrSharingChanged):
		msg = "aiSharingChanged"
		c.Response.Status = 409
	case errors.Is(err, ai.ErrTransferNoop):
		msg = "aiTransferNoop"
		c.Response.Status = 409
	case errors.Is(err, ai.ErrTaskNotFound):
		msg = "aiTaskNotFound"
		c.Response.Status = 404
	case errors.Is(err, ai.ErrTaskLimit):
		msg = "aiTaskLimit"
		c.Response.Status = 429
	case errors.Is(err, notefiles.ErrCopyMissing):
		msg = "aiAttachmentMissing"
		c.Response.Status = 409
	case errors.Is(err, notefiles.ErrCopyInvalid):
		msg = "aiAttachmentInvalid"
		c.Response.Status = 409
	case errors.Is(err, notefiles.ErrCopyFailed):
		msg = "aiAttachmentCopyFailed"
		c.Response.Status = 503
	case errors.Is(err, ai.ErrEventsExpired):
		msg = "aiEventsExpired"
		c.Response.Status = 409
	case errors.Is(err, ai.ErrEventsUnavailable):
		msg = "aiEventsUnavailable"
		c.Response.Status = 503
	case errors.Is(err, ai.ErrCredentials):
		msg = "aiCredentialsUnavailable"
		c.Response.Status = 503
	case errors.Is(err, ai.ErrProviderCredentials):
		msg = "aiProviderCredentialsRejected"
		c.Response.Status = 400
	case errors.Is(err, ai.ErrProviderLimit):
		msg = "aiProviderRateLimited"
		c.Response.Status = 429
	case errors.Is(err, ai.ErrProviderResponse):
		msg = ai.ErrProviderResponse.Error()
		c.Response.Status = 502
	case errors.Is(err, ai.ErrProvider):
		msg = "aiProviderUnavailable"
		c.Response.Status = 502
	case errors.Is(err, context.DeadlineExceeded):
		msg = "aiTimeout"
		c.Response.Status = 504
	}
	var attachment *ai.AttachmentError
	if errors.As(err, &attachment) {
		return c.RenderJSON(map[string]interface{}{"Ok": false, "Msg": msg, "AttachmentId": attachment.ID})
	}
	return c.RenderJSON(info.Re{Ok: false, Msg: msg})
}

func (c Api2) AIProfiles() revel.Result {
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	profiles, err := store.List(ctx, c.GetUserId())
	if err != nil {
		return c.aiError(err)
	}
	c.Response.Out.Header().Set("Cache-Control", "no-store")
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Profiles": profiles})
}

func (c Api2) AICreateProfile() revel.Result          { return c.aiSaveProfile("", true) }
func (c Api2) AIUpdateProfile(id string) revel.Result { return c.aiSaveProfile(id, false) }
func (c Api2) aiSaveProfile(id string, create bool) revel.Result {
	var payload struct {
		ai.Profile
		APIKey *string `json:"apiKey"`
	}
	if err := c.body(&payload); err != nil {
		c.Response.Status = 400
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	if create {
		payload.ID = ""
		payload.Version = 0
	} else {
		payload.ID = id
	}
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	p, err := store.Save(ctx, c.GetUserId(), payload.Profile, payload.APIKey)
	if err != nil {
		return c.aiError(err)
	}
	c.Response.Out.Header().Set("Cache-Control", "no-store")
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Profile": p})
}

func (c Api2) AIDeleteProfile(id string) revel.Result {
	var payload struct {
		Version int64 `json:"version"`
	}
	if err := c.body(&payload); err != nil {
		c.Response.Status = 400
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if err = store.Delete(ctx, c.GetUserId(), id, payload.Version); err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(info.Re{Ok: true})
}

func (c Api2) AITestProfile(id string) revel.Result {
	var payload struct {
		Version int64 `json:"version"`
	}
	if err := c.body(&payload); err != nil {
		c.Response.Status = 400
		return c.RenderJSON(info.Re{Ok: false, Msg: "invalidJSON"})
	}
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	store.Admit = service.ReserveAIProxy
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	_, err = store.Proxy(ctx, c.GetUserId(), ai.ProxyRequest{ProfileID: id, ProfileVersion: payload.Version, ConversationID: bson.NewObjectId().Hex(), Messages: []ai.ProxyMessage{{ChatMessage: ai.ChatMessage{Role: "user", Content: "Reply OK."}}}}, nil)
	if err != nil {
		return c.aiError(err)
	}
	return c.RenderJSON(info.Re{Ok: true})
}
