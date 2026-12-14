package ai

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
)

// Keep the public error code stable while recording only fixed diagnostic
// labels. Never record streamed text, tool data, or upstream error bodies.
type providerResponseDiagnostic string

const providerOutputTruncated providerResponseDiagnostic = "output_truncated"

func (providerResponseDiagnostic) Error() string { return ErrProviderResponse.Error() }
func (providerResponseDiagnostic) Unwrap() error { return ErrProviderResponse }

func logProviderResponseDiagnostic(ctx context.Context, p Profile, protocol string, err error) {
	var diagnostic providerResponseDiagnostic
	if !errors.As(err, &diagnostic) {
		return
	}
	base, _ := url.Parse(p.BaseURL)
	host := ""
	if base != nil {
		host = base.Hostname()
	}
	slog.WarnContext(ctx, "AI provider stream rejected", "host", host, "protocol", protocol, "reason", string(diagnostic))
}
