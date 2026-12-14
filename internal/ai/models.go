package ai

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// ModelCapability describes a model suggestion and its documented options.
type ModelCapability struct {
	ID              string   `json:"id"`
	ReasoningLevels []string `json:"reasoningLevels"`
	Source          string   `json:"source"`
}

func documentedModels(style string) []ModelCapability {
	switch style {
	case "openai-chat":
		source := "https://developers.openai.com/api/docs/models/gpt-5.4"
		levels := []string{"default", "none", "low", "medium", "high", "xhigh"}
		return []ModelCapability{
			{ID: "gpt-5.4", ReasoningLevels: append([]string{}, levels...), Source: source},
			{ID: "gpt-5.4-2026-03-05", ReasoningLevels: append([]string{}, levels...), Source: source},
			{ID: "gpt-6-luna", ReasoningLevels: []string{"default", "none", "low", "medium", "high", "xhigh", "max"}, Source: "https://developers.openai.com/api/docs/models/gpt-6-luna"},
		}
	case "anthropic-messages":
		return []ModelCapability{
			{ID: "claude-sonnet-5", ReasoningLevels: []string{"off", "default", "low", "medium", "high", "xhigh", "max"}, Source: "https://platform.claude.com/docs/en/build-with-claude/effort"},
			{ID: "claude-opus-5-5", ReasoningLevels: []string{"default", "low", "medium", "high", "xhigh", "max"}, Source: "https://platform.claude.com/docs/en/build-with-claude/effort"},
		}
	}
	return []ModelCapability{}
}

func canonicalReasoning(style, level string) string {
	if style == "openai-chat" && (level == "" || level == "off") {
		return "default"
	}
	if style == "anthropic-messages" && level == "" {
		return "off"
	}
	return level
}

// ReasoningRule is evaluated in order after exact model suggestions. Patterns
// match the model ID after a provider namespace and before a dated snapshot.
type ReasoningRule struct {
	Pattern string   `json:"pattern"`
	Hosts   []string `json:"hosts,omitempty"`
	Levels  []string `json:"reasoningLevels"`
	wire    string
}

func openAIReasoningRules() []ReasoningRule {
	return []ReasoningRule{
		{Pattern: `^gpt-(5\.6(?:-(?:sol|terra|luna))?|6-(?:luna|sol))$`, Levels: []string{"default", "none", "low", "medium", "high", "xhigh", "max"}},
		{Pattern: `^gpt-6(?:\.[0-9]+)?-(?:astra|sol|luna|terra)$`, Levels: []string{"default", "low", "medium", "high", "xhigh", "max"}},
		{Pattern: `^gpt-5\.[245](?:-(?:mini|nano|codex))?$`, Levels: []string{"default", "none", "low", "medium", "high", "xhigh"}},
		{Pattern: `^gpt-5\.1(?:-(?:mini|nano|codex))?$`, Levels: []string{"default", "none", "low", "medium", "high"}},
		{Pattern: `^gpt-5(?:-(?:mini|nano))?$`, Levels: []string{"default", "minimal", "low", "medium", "high"}},
		{Pattern: `^gpt-(?:[56]|[7-9]|[1-9][0-9]+)(?:[.-][a-z0-9.-]+)?$`, Levels: []string{"default", "low", "medium", "high"}},
		{Pattern: `^(?:o(?:1|3|4)(?:-mini)?|gpt-oss-(?:20b|120b))$`, Levels: []string{"default", "low", "medium", "high"}},
		{Pattern: `^gemini-4-(?:neon|hydrogen)(?:-[a-z0-9.-]+)?$`, Levels: []string{"default", "low", "medium", "high", "xhigh"}},
		{Pattern: `^gemini-3(?:\.1)?-flash(?:-[a-z0-9.-]+)?$`, Levels: []string{"default", "minimal", "low", "medium", "high"}},
		{Pattern: `^gemini-2\.5-flash(?:-[a-z0-9.-]+)?$`, Levels: []string{"default", "none", "low", "medium", "high"}},
		{Pattern: `^gemini-2\.5-pro(?:-[a-z0-9.-]+)?$`, Levels: []string{"default", "low", "medium", "high"}},
		{Pattern: `^qwen3\.[56]-(?:plus|flash)$`, Hosts: []string{"dashscope.aliyuncs.com", "dashscope-intl.aliyuncs.com", "dashscope-us.aliyuncs.com"}, Levels: []string{"default", "none", "on"}, wire: "enable_thinking"},
	}
}

type compiledReasoningRule struct {
	ReasoningRule
	pattern *regexp.Regexp
}

var chatReasoningRules = func() []compiledReasoningRule {
	var rules []compiledReasoningRule
	for _, rule := range openAIReasoningRules() {
		rules = append(rules, compiledReasoningRule{rule, regexp.MustCompile(rule.Pattern)})
	}
	return rules
}()

var modelSnapshotSuffix = regexp.MustCompile(`-[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

func chatReasoningRule(model, baseURL string) *compiledReasoningRule {
	model = strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndexByte(model, '/'); i >= 0 {
		model = model[i+1:]
	}
	model = modelSnapshotSuffix.ReplaceAllString(model, "")
	endpoint, _ := url.Parse(strings.TrimSpace(baseURL))
	for i := range chatReasoningRules {
		rule := &chatReasoningRules[i]
		if len(rule.Hosts) > 0 && (endpoint == nil || !slices.Contains(rule.Hosts, strings.ToLower(endpoint.Hostname()))) {
			continue
		}
		if rule.pattern.MatchString(model) {
			return rule
		}
	}
	return nil
}

func modelReasoningLevels(style, model, baseURL string) []string {
	for _, candidate := range documentedModels(style) {
		if candidate.ID == model {
			return candidate.ReasoningLevels
		}
	}
	switch style {
	case "openai-chat":
		if rule := chatReasoningRule(model, baseURL); rule != nil {
			return rule.Levels
		}
		return []string{"default"}
	case "anthropic-messages":
		return []string{"off"}
	}
	return nil
}
func normalizeReasoning(profile *Profile) error {
	if profile.Reasoning == "" {
		levels := modelReasoningLevels(profile.APIStyle, profile.Model, profile.BaseURL)
		if len(levels) == 0 {
			return ErrProfile
		}
		profile.Reasoning = levels[0]
	} else {
		profile.Reasoning = canonicalReasoning(profile.APIStyle, profile.Reasoning)
	}
	for _, level := range modelReasoningLevels(profile.APIStyle, profile.Model, profile.BaseURL) {
		if level == profile.Reasoning {
			return nil
		}
	}
	return ErrProfile
}

// ReasoningLevels is the union of implemented options. Validation uses the
// individual protocol/model rules, never this aggregate list.
func ReasoningLevels() []string {
	return []string{"default", "off", "none", "on", "minimal", "low", "medium", "high", "xhigh", "max"}
}
