package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gemsnote/gemsnote/app/service"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
)

func (c Api2) AIEvents(id, cursor string) revel.Result {
	if cursor == "" {
		cursor = "0-0"
	}
	if !ai.ValidCursor(cursor) {
		return c.aiError(ai.ErrTask)
	}
	store, err := service.AIProfiles()
	if err != nil {
		return c.aiError(err)
	}
	tasks := ai.Tasks{DB: store.DB, Limits: store.Limits}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if _, err = tasks.Get(ctx, c.GetUserId(), id); err != nil {
		return c.aiError(err)
	}
	events, err := service.AIEvents()
	if err != nil {
		return c.aiError(err)
	}
	if _, err = events.Read(ctx, id, cursor); err != nil {
		events.Redis.Close()
		return c.aiError(err)
	}
	owner, token, lease := c.GetUserId(), c.GetApi2Token(), bson.NewObjectId().Hex()
	if err = events.AcquireStream(ctx, owner, lease); err != nil {
		events.Redis.Close()
		return c.aiError(err)
	}
	return aiEventsResult{Tasks: tasks, Events: events, Owner: owner, ID: id, Cursor: cursor, Lease: lease, Authorized: func(ctx context.Context) (bool, error) {
		return service.AIIdentity(ctx, store.DB, owner, token)
	}}
}

type aiEventsResult struct {
	Tasks                    ai.Tasks
	Events                   ai.Events
	Owner, ID, Cursor, Lease string
	Authorized               func(context.Context) (bool, error)
}

func (r aiEventsResult) Apply(req *revel.Request, resp *revel.Response) {
	defer r.Events.Redis.Close()
	defer r.Events.ReleaseStream(r.Owner, r.Lease)
	w, ok := resp.Out.Server.GetRaw().(http.ResponseWriter)
	if !ok {
		resp.Status = 503
		resp.WriteHeader(503, "application/json")
		resp.Out.Write([]byte(`{"Ok":false,"Msg":"aiEventsUnavailable"}`))
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "stream unavailable", 503)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	resp.Status = http.StatusOK
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	ctx, cancel := context.WithTimeout(req.Context(), 20*time.Second)
	defer cancel()
	responseControl := http.NewResponseController(w)
	defer responseControl.SetWriteDeadline(time.Time{})
	send := func(id, kind string, data interface{}) bool {
		if ctx.Err() != nil {
			return false
		}
		deadline, _ := ctx.Deadline()
		if next := time.Now().Add(5 * time.Second); next.Before(deadline) {
			deadline = next
		}
		responseControl.SetWriteDeadline(deadline)
		raw, err := json.Marshal(data)
		if err != nil {
			return false
		}
		if id != "" {
			if _, err = fmt.Fprintf(w, "id: %s\n", id); err != nil {
				return false
			}
		}
		if _, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, raw); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	lastUpdate := time.Time{}
	for {
		if ctx.Err() != nil {
			return
		}
		checkCtx, stop := context.WithTimeout(ctx, 3*time.Second)
		authorized, authErr := r.Authorized(checkCtx)
		if authErr != nil || !authorized {
			stop()
			code := "NOTLOGIN"
			if authErr != nil {
				code = "aiEventsUnavailable"
			}
			send("", "error", map[string]string{"code": code})
			return
		}
		run, err := r.Tasks.Get(checkCtx, r.Owner, r.ID)
		if err != nil {
			stop()
			if ctx.Err() != nil {
				return
			}
			code := "aiEventsUnavailable"
			if errors.Is(err, ai.ErrTaskNotFound) {
				code = "aiTaskNotFound"
			}
			send("", "error", map[string]string{"code": code})
			return
		}
		batch, err := r.Events.Read(checkCtx, r.ID, r.Cursor)
		stop()
		if err != nil {
			code := "aiEventsUnavailable"
			if errors.Is(err, ai.ErrEventsExpired) {
				code = "aiEventsExpired"
			}
			send("", "error", map[string]string{"code": code})
			return
		}
		for _, event := range batch {
			if !send(event.ID, event.Type, event.Data) {
				return
			}
			r.Cursor = event.ID
		}
		if !run.UpdatedAt.Equal(lastUpdate) {
			if !send("", "snapshot", run) {
				return
			}
			lastUpdate = run.UpdatedAt
		}
		if run.Status != "queued" && run.Status != "running" {
			send("", "end", map[string]string{"status": run.Status})
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
