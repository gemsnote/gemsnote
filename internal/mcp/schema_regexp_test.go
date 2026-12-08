package mcp

import (
	"encoding/json"
	"testing"
)

func TestWeatherTimezoneSchemaECMAScriptCompatibility(t *testing.T) {
	pattern := `^(?:auto|[A-Za-z][A-Za-z0-9_+-]{0,40}(?:\/[A-Za-z0-9_+-]{1,40}){0,2})$`
	raw, _ := json.Marshal(map[string]any{"$schema": "http://json-schema.org/draft-07/schema#", "type": "object", "properties": map[string]any{"timezone": map[string]any{"type": "string", "pattern": pattern}}, "required": []string{"timezone"}})
	compiled, err := resolveSchema(raw)
	if err != nil {
		t.Fatal("valid timezone schema rejected", err)
	}
	for _, value := range []string{"auto", "Europe/Berlin", "America/Argentina/Buenos_Aires"} {
		if err = compiled.Validate(map[string]any{"timezone": value}); err != nil {
			t.Fatal(value, err)
		}
	}
	for _, value := range []string{"", "../etc/passwd", "Europe/Berlin/Extra/Fourth", "Europe/Berlin\n"} {
		if err = compiled.Validate(map[string]any{"timezone": value}); err == nil {
			t.Fatal("invalid timezone accepted", value)
		}
	}
}
func TestSchemaRegexpPreservesLiteralBackslashes(t *testing.T) {
	for _, item := range []struct{ pattern, value string }{{`^a\/b$`, "a/b"}, {`^a\\/b$`, `a\/b`}, {`^a\\\/b$`, `a\/b`}} {
		r, err := boundedRegexp(item.pattern)
		if err != nil {
			t.Fatal(item.pattern, err)
		}
		if !r.MatchString(item.value) {
			t.Fatal("escape semantics changed", item.pattern, item.value)
		}
	}
	if _, err := boundedRegexp(`(a{1000}){1000}`); err == nil {
		t.Fatal("excessive regex expansion accepted")
	}
}
