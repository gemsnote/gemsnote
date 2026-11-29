package ai

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
)

var ErrLimits = errors.New("aiInvalidLimits")

// Limits are operator policy, never values supplied by a profile owner or model.
// Web and AI workers must load the same configuration.
type Limits struct {
	MaxSessions        int `json:"maxSessions"`
	DailyRuns          int `json:"dailyRuns"`
	ActiveRuns         int `json:"activeRuns"`
	MaxRounds          int `json:"maxRounds"`
	TaskTimeoutSeconds int `json:"taskTimeoutSeconds"`
	MaxInputTokens     int `json:"maxInputTokens"`
	MaxOutputTokens    int `json:"maxOutputTokens"`
	MaxResponseTokens  int `json:"maxResponseTokens"`
	MaxReadNotes       int `json:"maxReadNotes"`
}

func DefaultLimits() Limits {
	return Limits{MaxSessions: 500, DailyRuns: 100, ActiveRuns: 3, MaxRounds: 8, TaskTimeoutSeconds: 240, MaxInputTokens: 100000, MaxOutputTokens: 16384, MaxResponseTokens: 4096, MaxReadNotes: 10}
}

func (l Limits) effective() Limits {
	if l == (Limits{}) {
		return DefaultLimits()
	}
	return l
}

// ParseLimits overlays explicitly configured fields onto bounded defaults.
// Null, unknown fields, trailing values and invalid ranges fail closed.
func ParseLimits(raw string) (Limits, error) {
	l := DefaultLimits()
	if strings.TrimSpace(raw) == "" {
		return l, nil
	}
	if len(raw) > 4096 || strings.TrimSpace(raw) == "null" {
		return Limits{}, ErrLimits
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &fields) != nil {
		return Limits{}, ErrLimits
	}
	for _, value := range fields {
		if string(value) == "null" {
			return Limits{}, ErrLimits
		}
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&l) != nil || d.Decode(new(interface{})) != io.EOF || !l.valid() {
		return Limits{}, ErrLimits
	}
	return l, nil
}

func (l Limits) valid() bool {
	return l.MaxSessions >= 1 && l.MaxSessions <= 10000 && l.DailyRuns >= 1 && l.DailyRuns <= 10000 &&
		l.ActiveRuns >= 1 && l.ActiveRuns <= 16 && l.MaxRounds >= 1 && l.MaxRounds <= 16 &&
		l.TaskTimeoutSeconds >= 5 && l.TaskTimeoutSeconds <= 240 && // shorter than the 5 minute execution lease
		l.MaxInputTokens >= 1024 && l.MaxInputTokens <= 1000000 && l.MaxOutputTokens >= 16 && l.MaxOutputTokens <= 65536 &&
		l.MaxResponseTokens >= 16 && l.MaxResponseTokens <= 16384 && l.MaxResponseTokens <= l.MaxOutputTokens && l.MaxReadNotes >= 1 && l.MaxReadNotes <= 50
}
