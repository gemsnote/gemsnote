package controllers

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gemsnote/gemsnote/internal/ai"
)

func TestAIProxyKeepsStreamOpenWhileProviderIsSilent(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		ctx, cancel := context.WithCancel(request.Context())
		defer cancel()
		w.Header().Set("Content-Type", "text/event-stream")
		stream := &aiProxyEventWriter{writer: w, control: http.NewResponseController(w), cancel: cancel}
		result, err := withAIProxyHeartbeat(ctx, stream, 5*time.Millisecond, func() (ai.ProxyResult, error) {
			select {
			case <-ctx.Done():
				return ai.ProxyResult{}, ctx.Err()
			case <-release:
				return ai.ProxyResult{}, nil
			}
		})
		if err == nil {
			_ = stream.send("result", result)
		}
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = 3 * time.Second
	response, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	scanner := bufio.NewScanner(response.Body)
	if !scanner.Scan() || scanner.Text() != ": keep-alive" {
		t.Fatalf("expected a heartbeat before releasing the provider: %q (%v)", scanner.Text(), scanner.Err())
	}
	close(release)
	for scanner.Scan() {
		if scanner.Text() == "event: result" {
			return
		}
	}
	t.Fatalf("expected a final result after the heartbeat: %v", scanner.Err())
}
