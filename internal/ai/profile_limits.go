package ai

import (
	"context"
	"errors"
	"math"
	"time"
)

// These are the owner's choices for this model configuration. Zero disables
// a quota/timeout; no deployment-level quota is applied to client agents.
type ProfileLimits struct {
	DailyRequests      int `json:"dailyRequests"`
	ConcurrentRequests int `json:"concurrentRequests"`
	MaxRounds          int `json:"maxRounds"`
	TimeoutSeconds     int `json:"timeoutSeconds"`
	MaxOutputTokens    int `json:"maxOutputTokens"`
}

func (l ProfileLimits) Valid(contextLimit int) bool {
	return l.DailyRequests >= 0 && l.ConcurrentRequests >= 0 && l.MaxRounds >= 0 && l.TimeoutSeconds >= 0 && int64(l.TimeoutSeconds) <= math.MaxInt64/int64(time.Second) && l.MaxOutputTokens >= 0 && l.MaxOutputTokens < contextLimit
}

var (
	ErrDailyQuota      = errors.New("aiDailyQuotaExceeded")
	ErrConcurrency     = errors.New("aiConcurrencyExceeded")
	ErrRoundQuota      = errors.New("aiRoundQuotaExceeded")
	ErrContextCapacity = errors.New("aiContextCapacityExceeded")
	ErrCompaction      = errors.New("aiCompactionFailed")
)

type profileRequestPolicy struct{}

func (s Profiles) proxyChat(ctx context.Context, owner string, p Profile, key, run string, messages []ChatMessage, tools []ToolDefinition, output int, emit func(string) error) (ChatResult, error) {
	// Compression may issue several paid requests. Recheck the captured
	// profile version before each one, so editing/revoking a configuration
	// cannot leave later requests using stale limits or credentials.
	current, currentKey, err := s.credential(ctx, owner, p.ID, p.Version)
	if err != nil {
		return ChatResult{}, err
	}
	p = current
	key = currentKey
	if p.Limits.MaxOutputTokens > 0 && (output == 0 || output > p.Limits.MaxOutputTokens) {
		output = p.Limits.MaxOutputTokens
	}
	if s.Admit != nil {
		release, err := s.Admit(ctx, owner, p, run)
		if err != nil {
			return ChatResult{}, err
		}
		defer release()
	}
	// The request context remains cancellable, including logout/revocation.
	// Positive timeouts come only from the saved account configuration.
	if p.Limits.TimeoutSeconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(p.Limits.TimeoutSeconds)*time.Second)
		defer cancel()
	}
	ctx = context.WithValue(ctx, profileRequestPolicy{}, true)
	return chatWithEvents(ctx, s.Policy, p, key, messages, tools, output, emit)
}
