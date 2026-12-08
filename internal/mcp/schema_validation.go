package mcp

import (
	"encoding/json"
	"regexp"
	"regexp/syntax"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func boundedJSON(value any, depth int, nodes *int) bool {
	*nodes++
	if s, ok := value.(string); ok {
		*nodes += len(s) / 64
	}
	if depth > 32 || *nodes > 8192 {
		return false
	}
	switch v := value.(type) {
	case json.Number:
		return numberBounded(v)
	case map[string]any:
		for key, child := range v {
			*nodes += len(key) / 64
			if !boundedJSON(child, depth+1, nodes) {
				return false
			}
		}
	case []any:
		for _, child := range v {
			if !boundedJSON(child, depth+1, nodes) {
				return false
			}
		}
	}
	return true
}

// The validator resolves references but does not expose a validation work budget.
// Reject cyclic/dynamic schemas and exponentially expanding reference graphs
// before handing an untrusted tool schema to it. Local acyclic $defs work;
// external references can never cause network access.
func safeSchema(raw json.RawMessage, work ...*int) bool {
	var root map[string]any
	if json.Unmarshal(raw, &root) != nil || root == nil {
		return false
	}
	count := 0
	if !boundedJSON(root, 0, &count) {
		return false
	}
	nodes := map[string]map[string]any{}
	edges := map[string][]string{}
	weights := map[string]int{}
	escape := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1") }
	var walk func(string, any) bool
	walk = func(path string, value any) bool {
		if len(nodes) >= 512 {
			return false
		}
		if _, ok := value.(bool); ok {
			nodes[path] = map[string]any{}
			return true
		}
		node, ok := value.(map[string]any)
		if !ok || len(nodes) >= 512 {
			return false
		}
		nodes[path] = node
		if pattern, exists := node["pattern"]; exists {
			p, ok := pattern.(string)
			if !ok {
				return false
			}
			cost, err := regexpCost(p)
			if err != nil {
				return false
			}
			weights[path] += cost
		}
		if patterns, ok := node["patternProperties"].(map[string]any); ok {
			for p := range patterns {
				cost, err := regexpCost(p)
				if err != nil {
					return false
				}
				weights[path] += cost
			}
		}
		// Local refs below a nested resource ID use a different URI base. The
		// bounded graph is intentionally rooted in this document, so accepting
		// nested IDs could hide an actual recursion behind a noncyclic root ref.
		if _, exists := node["$id"]; exists && path != "#" {
			return false
		}
		for _, key := range []string{"$dynamicRef", "$recursiveRef"} {
			if _, ok := node[key]; ok {
				return false
			}
		}
		if ref, ok := node["$ref"]; ok {
			target, ok := ref.(string)
			if !ok || !strings.HasPrefix(target, "#") {
				return false
			}
			edges[path] = append(edges[path], target)
		}
		child := func(suffix string, v any) bool {
			p := path + "/" + suffix
			if !walk(p, v) {
				return false
			}
			edges[path] = append(edges[path], p)
			return true
		}
		for _, key := range []string{"$defs", "definitions", "properties", "patternProperties", "dependentSchemas"} {
			if v, exists := node[key]; exists {
				m, ok := v.(map[string]any)
				if !ok {
					return false
				}
				for name, v := range m {
					if !child(key+"/"+escape(name), v) {
						return false
					}
				}
			}
		}
		for _, key := range []string{"additionalProperties", "unevaluatedProperties", "propertyNames", "items", "contains", "additionalItems", "if", "then", "else", "not", "unevaluatedItems"} {
			if v, ok := node[key]; ok {
				if !child(key, v) {
					return false
				}
			}
		}
		for _, key := range []string{"allOf", "anyOf", "oneOf", "prefixItems"} {
			if v, exists := node[key]; exists {
				a, ok := v.([]any)
				if !ok {
					return false
				}
				for i, v := range a {
					number, _ := json.Marshal(i)
					if !child(key+"/"+string(number), v) {
						return false
					}
				}
			}
		}
		// Draft-07's schema-valued dependencies also introduce reference edges.
		if v, ok := node["dependencies"].(map[string]any); ok {
			for name, v := range v {
				if _, schema := v.(map[string]any); schema && !child("dependencies/"+escape(name), v) {
					return false
				}
			}
		}
		return true
	}
	if !walk("#", root) {
		return false
	}
	state := map[string]int{}
	cost := map[string]int{}
	var visit func(string) bool
	visit = func(path string) bool {
		if state[path] == 1 {
			return false
		}
		if state[path] == 2 {
			return true
		}
		if nodes[path] == nil {
			return false
		}
		state[path] = 1
		cost[path] = 1 + weights[path]
		for _, edge := range edges[path] {
			if !visit(edge) {
				return false
			}
			cost[path] += cost[edge]
			if cost[path] > 8192 {
				return false
			}
		}
		state[path] = 2
		return true
	}
	if !visit("#") {
		return false
	}
	if len(work) > 0 && work[0] != nil {
		*work[0] = cost["#"]
	}
	return true
}

// Count repetition expansion before regexp.Compile simplifies the syntax tree.
// RE2 avoids backtracking, but large programs still consume CPU and memory.
func regexpCost(pattern string) (int, error) {
	if len(pattern) > 1024 {
		return 0, ErrSchema
	}
	r, err := syntax.Parse(schemaRegexp(pattern), syntax.Perl)
	if err != nil {
		return 0, ErrSchema
	}
	var count func(*syntax.Regexp) int
	count = func(r *syntax.Regexp) int {
		cost := 1
		// A character class is one RE2 matching instruction, not one per range
		// endpoint. Charge its range storage separately to retain a memory bound.
		if r.Op == syntax.OpCharClass {
			cost += len(r.Rune) / 64
		} else {
			cost += len(r.Rune)
		}
		for _, child := range r.Sub {
			cost += count(child)
			if cost > 1024 {
				return 1025
			}
		}
		if r.Op == syntax.OpRepeat {
			repetitions := r.Max
			if repetitions < 0 {
				repetitions = r.Min + 1
			}
			if repetitions > 0 {
				cost *= repetitions
			}
		}
		return cost
	}
	cost := count(r)
	if cost > 1024 {
		return 0, ErrSchema
	}
	return cost, nil
}

func boundedRegexp(pattern string) (jsonschema.Regexp, error) {
	if _, err := regexpCost(pattern); err != nil {
		return nil, err
	}
	return regexp.Compile(schemaRegexp(pattern))
}

// JSON Schema uses ECMAScript regexp syntax, where escaping '/' is valid.
// Go RE2 rejects that escape. Normalize only escaped slash pairs, preserving
// literal backslashes and every existing complexity/validation bound.
func schemaRegexp(pattern string) string {
	var out strings.Builder
	for i := 0; i < len(pattern); i++ {
		if pattern[i] == '\\' && i+1 < len(pattern) {
			if pattern[i+1] == '/' {
				out.WriteByte('/')
			} else {
				out.WriteByte(pattern[i])
				out.WriteByte(pattern[i+1])
			}
			i++
		} else {
			out.WriteByte(pattern[i])
		}
	}
	return out.String()
}
