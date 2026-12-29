package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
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
	store.Admit = service.ReserveAIProxy
	if strings.Contains(c.Request.Header.Get("Accept"), "text/event-stream") {
		return aiProxyStream{Store: store, Owner: c.GetUserId(), Token: c.GetApi2Token(), Payload: payload}
	}
	ctx, cancel := context.WithCancel(c.Request.Context())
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
}

func (r aiProxyStream) Apply(request *revel.Request, response *revel.Response) {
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
	ctx, cancel := context.WithCancel(request.Context())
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
	stream := &aiProxyEventWriter{writer: writer, control: control, cancel: cancel}
	result, err := withAIProxyHeartbeat(ctx, stream, 15*time.Second, func() (ai.ProxyResult, error) {
		return r.Store.Proxy(ctx, r.Owner, r.Payload, func(text string) error {
			return stream.send("delta", map[string]string{"text": text})
		}, func() error {
			return stream.send("restart", struct{}{})
		})
	})
	if request.Context().Err() != nil || stream.failed() {
		return
	}
	if err != nil {
		code := "aiProviderUnavailable"
		switch err.Error() {
		case "aiInvalidProfile", "aiProfileConflict", "aiContextChanged", "aiTaskLimit", "aiInvalidTask", "aiEndpointNotAllowed", "aiProxyNotConfigured", "aiProxyUnavailable", "aiCredentialsUnavailable", "aiProviderCredentialsRejected", "aiProviderRateLimited", "aiInvalidProviderResponse", "aiDailyQuotaExceeded", "aiConcurrencyExceeded", "aiRoundQuotaExceeded", "aiContextCapacityExceeded", "aiCompactionFailed":
			code = err.Error()
		}
		if errors.Is(err, ai.ErrProviderResponse) {
			code = ai.ProviderResponseCode(err)
		}
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			code = "aiTimeout"
		}
		_ = stream.send("error", map[string]string{"code": code})
		return
	}
	_ = stream.send("result", result)
}

// A single lock serializes text, heartbeats, and final SSE frames.
type aiProxyEventWriter struct {
	mu      sync.Mutex
	writer  io.Writer
	control *http.ResponseController
	cancel  context.CancelFunc
	err     error
}

func (w *aiProxyEventWriter) failed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err != nil
}

func (w *aiProxyEventWriter) write(frame string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return w.err
	}
	_ = w.control.SetWriteDeadline(time.Now().Add(5 * time.Second))
	defer w.control.SetWriteDeadline(time.Time{})
	_, w.err = io.WriteString(w.writer, frame)
	if w.err == nil {
		w.err = w.control.Flush()
	}
	if w.err != nil {
		w.cancel()
	}
	return w.err
}

func (w *aiProxyEventWriter) send(kind string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return w.write(fmt.Sprintf("event: %s\ndata: %s\n\n", kind, raw))
}

func withAIProxyHeartbeat(ctx context.Context, stream *aiProxyEventWriter, interval time.Duration, run func() (ai.ProxyResult, error)) (ai.ProxyResult, error) {
	ctx, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if ctx.Err() != nil || stream.write(": keep-alive\n\n") != nil {
					return
				}
			}
		}
	}()
	defer func() {
		stop()
		<-stopped
	}()
	return run()
}
