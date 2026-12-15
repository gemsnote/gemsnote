package ai

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"strings"

	appversion "github.com/gemsnote/gemsnote/app/version"
)

const clineChatBaseURL = "https://api.cline.bot/api/v1"

// Protocol describes implemented wire capabilities, not an unverified model list.
type Protocol struct {
	ID              string            `json:"id"`
	Label           string            `json:"label"`
	DefaultBaseURL  string            `json:"defaultBaseUrl"`
	ReasoningLevels []string          `json:"reasoningLevels"`
	ReasoningRules  []ReasoningRule   `json:"reasoningRules,omitempty"`
	Models          []ModelCapability `json:"models"`
}

func Protocols() []Protocol {
	return []Protocol{
		{ID: "openai-chat", Label: "OpenAI Chat Completions", DefaultBaseURL: "https://api.openai.com/v1", ReasoningLevels: []string{"default"}, Models: documentedModels("openai-chat"), ReasoningRules: openAIReasoningRules()},
		{ID: "anthropic-messages", Label: "Anthropic Messages", DefaultBaseURL: "https://api.anthropic.com/v1", ReasoningLevels: []string{"off"}, Models: documentedModels("anthropic-messages")},
	}
}
func APIStyles() []string {
	styles := []string{}
	for _, protocol := range Protocols() {
		styles = append(styles, protocol.ID)
	}
	return styles
}

func supportedAPIStyle(style string) bool {
	for _, supported := range APIStyles() {
		if style == supported {
			return true
		}
	}
	return false
}

// Both adapters share DNS pinning, origin policy, redirect refusal, deadlines
// and redacted HTTP failures. Only provider credentials enter this transport.
func modelRequest(ctx context.Context, policy OutboundPolicy, p Profile, key, path string, body []byte) (*http.Response, func(), error) {
	client, err := policy.client(p.BaseURL, p.usesProxy())
	if err != nil {
		return nil, nil, err
	}
	if ctx.Value(profileRequestPolicy{}) == true {
		client.Timeout = 0
		if transport, ok := client.Transport.(*http.Transport); ok {
			transport.ResponseHeaderTimeout = 0
		}
	}
	cleanup := client.CloseIdleConnections
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.BaseURL, "/")+path, bytes.NewReader(body))
	if err != nil {
		cleanup()
		return nil, nil, ErrEndpoint
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if p.APIStyle == "anthropic-messages" {
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2026-10-21")
	} else {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	setProviderHeaders(req, p)
	response, err := client.Do(req)
	if err != nil {
		cleanup()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		reason := providerTransportFailureReason(err)
		providerDiagnosticLogger.WarnContext(ctx, "AI provider request failed", "host", req.URL.Hostname(),
			"endpoint", path, "proxy", p.usesProxy(), "reason", reason)
		if errors.Is(err, ErrProxyUnavailable) {
			return nil, nil, ErrProxyUnavailable
		}
		if errors.Is(err, ErrEndpoint) {
			return nil, nil, ErrEndpoint
		}
		return nil, nil, ErrProvider
	}
	failure := error(nil)
	switch {
	case response.StatusCode == 401 || response.StatusCode == 403:
		failure = ErrProviderCredentials
	case response.StatusCode == 429:
		failure = ErrProviderLimit
	case response.StatusCode != http.StatusOK:
		failure = ErrProvider
	}
	if failure != nil {
		providerDiagnosticLogger.WarnContext(ctx, "AI provider HTTP request rejected", "host", req.URL.Hostname(),
			"endpoint", path, "proxy", p.usesProxy(), "status", response.StatusCode)
		response.Body.Close()
		cleanup()
		return nil, nil, failure
	}
	return response, cleanup, nil
}

func providerTransportFailureReason(err error) string {
	var dns *net.DNSError
	var certificate *tls.CertificateVerificationError
	var network net.Error
	switch {
	case errors.Is(err, ErrProxyUnavailable):
		return "proxy_unavailable"
	case errors.Is(err, ErrEndpoint):
		return "endpoint_not_allowed"
	case errors.As(err, &dns):
		return "dns_error"
	case errors.As(err, &certificate):
		return "tls_certificate_error"
	case errors.As(err, &network) && network.Timeout():
		return "connection_timeout"
	default:
		return "transport_error"
	}
}

func setProviderHeaders(req *http.Request, p Profile) {
	base := strings.TrimRight(p.BaseURL, "/")
	if p.APIStyle != "openai-chat" {
		return
	}
	switch base {
	case "https://opencode.ai/inference/go/v1":
		session, _ := req.Context().Value(providerSessionKey{}).(string)
		if session == "" {
			if scope, ok := req.Context().Value(providerRunKey{}).(providerRunScope); ok {
				session = scope.Run
			}
		}
		if session != "" {
			req.Header.Set("x-opencode-session", session)
		}
		req.Header.Set("User-Agent", "gemsnote/"+appversion.Current)
	case clineChatBaseURL:
		req.Header.Set("X-Response-Format", "openai")
	}
}

func accountChatUsage(result *ChatResult, bodyBytes int) {
	if result.InputTokens <= 0 {
		result.InputTokens = bodyBytes
	}
	if result.OutputTokens <= 0 {
		result.OutputTokens = len(result.Message.Content)
		if result.Message.continuation != nil {
			result.OutputTokens += result.Message.continuation.bytes
		}
		for _, call := range result.Message.ToolCalls {
			result.OutputTokens += len(call.Function.Arguments)
		}
	}
}
