package mcp

import (
	"encoding/json"
	"io"
	"strings"
)

// Limits are operator settings shared by all web instances. Tool/model/user
// input cannot increase them. Protocol and result-size bounds remain fixed.
type Limits struct {
	UserConcurrency    int `json:"userConcurrency"`
	ServiceConcurrency int `json:"serviceConcurrency"`
	UserDailyCalls     int `json:"userDailyCalls"`
	ServiceDailyCalls  int `json:"serviceDailyCalls"`
}

func DefaultLimits() Limits {
	return Limits{UserConcurrency: 2, ServiceConcurrency: 8, UserDailyCalls: 500, ServiceDailyCalls: 5000}
}

func (l Limits) ForService(s Service) Limits {
	if s.Concurrency > 0 && s.Concurrency < l.ServiceConcurrency {
		l.ServiceConcurrency = s.Concurrency
	}
	if s.DailyCalls > 0 && s.DailyCalls < l.ServiceDailyCalls {
		l.ServiceDailyCalls = s.DailyCalls
	}
	return l
}
func ParseLimits(raw string) (Limits, error) {
	l := DefaultLimits()
	if strings.TrimSpace(raw) == "" {
		return l, nil
	}
	if len(raw) > 4096 || strings.TrimSpace(raw) == "null" {
		return Limits{}, ErrInvalid
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &fields) != nil {
		return Limits{}, ErrInvalid
	}
	for _, v := range fields {
		if string(v) == "null" {
			return Limits{}, ErrInvalid
		}
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&l) != nil || d.Decode(new(any)) != io.EOF || l.UserConcurrency < 1 || l.UserConcurrency > 16 || l.ServiceConcurrency < 1 || l.ServiceConcurrency > 128 || l.UserDailyCalls < 1 || l.UserDailyCalls > 100000 || l.ServiceDailyCalls < 1 || l.ServiceDailyCalls > 1000000 {
		return Limits{}, ErrInvalid
	}
	return l, nil
}
