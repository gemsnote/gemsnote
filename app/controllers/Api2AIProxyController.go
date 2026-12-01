package controllers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gemsnote/gemsnote/app/service"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/revel/revel"
)

// AIProxy executes a single model round. The browser owns the agent loop,
// authorization prompts and ordinary note API calls.
func (c Api2) AIProxy() revel.Result {
	var payload ai.ProxyRequest
	if err := c.body(&payload); err != nil {
		return c.aiError(ai.ErrTask)
	}
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	release, err := service.ReserveAIProxy(c.GetUserId(), store.Limits)
	if err != nil {
		return c.aiError(err)
	}
	if strings.Contains(c.Request.Header.Get("Accept"), "text/event-stream") {
		return aiProxyStream{Store: store, Owner: c.GetUserId(), Token: c.GetApi2Token(), Payload: payload, Release: release}
	}
	defer release()
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(store.Limits.TaskTimeoutSeconds)*time.Second)
	defer cancel()
	owner, token := c.GetUserId(), c.GetApi2Token()
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				ok, err := service.AIIdentity(ctx, store.DB, owner, token)
				if err != nil || !ok {
					cancel()
					return
				}
			}
		}
	}()
	result, err := store.Proxy(ctx, owner, payload, nil)
	if err != nil {
		return c.aiError(err)
	}
	c.Response.Out.Header().Set("Cache-Control", "no-store")
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Result": result})
}

type aiProxyStream struct {
	Store        ai.Profiles
	Owner, Token string
	Payload      ai.ProxyRequest
	Release      func()
}

func (r aiProxyStream) Apply(request *revel.Request, response *revel.Response) {
	defer r.Release()
	writer, ok := response.Out.Server.GetRaw().(http.ResponseWriter)
	if !ok {
		return
	}
	flusher, ok := writer.(http.Flusher)
	if !ok {
		http.Error(writer, "stream unavailable", 503)
		return
	}
	writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Accel-Buffering", "no")
	response.Status = 200
	writer.WriteHeader(200)
	flusher.Flush()
	ctx, cancel := context.WithTimeout(request.Context(), time.Duration(r.Store.Limits.TaskTimeoutSeconds)*time.Second)
	defer cancel()
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				ok, err := service.AIIdentity(ctx, r.Store.DB, r.Owner, r.Token)
				if err != nil || !ok {
					cancel()
					return
				}
			}
		}
	}()
	control := http.NewResponseController(writer)
	defer control.SetWriteDeadline(time.Time{})
	send := func(kind string, value interface{}) error {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		control.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err = fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", kind, raw); err != nil {
			cancel()
			return err
		}
		flusher.Flush()
		return nil
	}
	result, err := r.Store.Proxy(ctx, r.Owner, r.Payload, func(text string) error { return send("delta", map[string]string{"text": text}) })
	if err != nil {
		code := "aiProviderUnavailable"
		switch err.Error() {
		case "aiInvalidProfile", "aiProfileConflict", "aiContextChanged", "aiTaskLimit", "aiInvalidTask", "aiEndpointNotAllowed", "aiCredentialsUnavailable", "aiProviderCredentialsRejected", "aiProviderRateLimited", "aiInvalidProviderResponse":
			code = err.Error()
		}
		if ctx.Err() != nil {
			code = "aiTimeout"
		}
		_ = send("error", map[string]string{"code": code})
		return
	}
	_ = send("result", result)
}
