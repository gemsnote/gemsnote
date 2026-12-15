package ai

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"os"
)

// Revel redirects the standard logger through its INFO channel. Keep AI
// diagnostics available when that channel is disabled in production.
var providerDiagnosticLogger = slog.New(slog.NewTextHandler(os.Stderr, nil))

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
	providerDiagnosticLogger.WarnContext(ctx, "AI provider stream rejected", "host", host, "protocol", protocol, "reason", string(diagnostic))
}
