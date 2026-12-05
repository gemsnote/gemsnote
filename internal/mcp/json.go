package mcp

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

func numberBounded(n json.Number) bool {
	s := string(n)
	if len(s) > 128 {
		return false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		exponent, err := strconv.ParseInt(s[i+1:], 10, 32)
		if err != nil || exponent < -308 || exponent > 308 {
			return false
		}
	}
	return true
}

// Preserve integer IDs and decimal values in canonicalization. Converting to
// float64 before dispatch can silently select a different external record.
// Bounds prevent schema validation's exact rational arithmetic from expanding
// a tiny exponent literal into an unbounded allocation.
func decodeObject(raw []byte) (map[string]any, error) {
	if !utf8.Valid(raw) {
		return nil, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var object map[string]any
	if d.Decode(&object) != nil || object == nil || d.Decode(new(any)) != io.EOF {
		return nil, ErrInvalid
	}
	count := 0
	if !boundedJSON(object, 0, &count) {
		return nil, ErrInvalid
	}
	return object, nil
}

// A misconfigured upstream may echo its authorization value in diagnostics,
// tool schemas or results. Reject that response before it enters the catalog,
// a receipt or the model context. Decode strings first so JSON escaping cannot
// bypass this guard. This cannot detect deliberate encoding by a malicious
// service; administrators must still trust the configured credential recipient.
func credentialEcho(raw []byte, secret string) bool {
	if secret == "" {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value any
	if d.Decode(&value) != nil {
		return true
	}
	var contains func(any, int) bool
	contains = func(v any, depth int) bool {
		if depth > 32 {
			return true
		}
		switch v := v.(type) {
		case string:
			return strings.Contains(v, secret)
		case json.Number:
			return strings.Contains(string(v), secret)
		case map[string]any:
			for k, child := range v {
				if strings.Contains(k, secret) || contains(child, depth+1) {
					return true
				}
			}
		case []any:
			for _, child := range v {
				if contains(child, depth+1) {
					return true
				}
			}
		}
		return false
	}
	return contains(value, 0)
}
