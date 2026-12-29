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

const (
	providerOutputTruncated      providerResponseDiagnostic = "output_truncated"
	providerInvalidChunkJSON     providerResponseDiagnostic = "invalid_chunk_json"
	providerInvalidChunkFields   providerResponseDiagnostic = "invalid_chunk_fields"
	providerMultipleChunkChoices providerResponseDiagnostic = "multiple_chunk_choices"
	providerStreamSizeLimit      providerResponseDiagnostic = "stream_size_limit"
	providerResponseSizeLimit    providerResponseDiagnostic = "response_size_limit"
)

func (providerResponseDiagnostic) Error() string { return ErrProviderResponse.Error() }
func (providerResponseDiagnostic) Unwrap() error { return ErrProviderResponse }

func providerSizeLimit(err error) bool {
	return errors.Is(err, providerStreamSizeLimit) || errors.Is(err, providerResponseSizeLimit)
}

// ProviderResponseCode publishes only fixed labels, never upstream content.
func ProviderResponseCode(err error) string {
	var diagnostic providerResponseDiagnostic
	errors.As(err, &diagnostic)
	switch diagnostic {
	case providerInvalidChunkJSON, "invalid_json":
		return "aiProviderMalformedJSON"
	case providerInvalidChunkFields:
		return "aiProviderInvalidChunkFields"
	case providerMultipleChunkChoices, "invalid_choice_count":
		return "aiProviderUnexpectedChoices"
	case providerStreamSizeLimit, providerResponseSizeLimit:
		return "aiProviderResponseTooLarge"
	case providerOutputTruncated:
		return "aiProviderOutputTruncated"
	default:
		return ErrProviderResponse.Error()
	}
}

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
