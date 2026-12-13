package ai

// ModelCapability is a documented candidate, not proof that a user's key has
// access. Match exact IDs only; aliases, other snapshots and compatible servers
// must not silently inherit an unverified model's reasoning options.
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
func modelReasoningLevels(style, model string) []string {
	for _, candidate := range documentedModels(style) {
		if candidate.ID == model {
			return candidate.ReasoningLevels
		}
	}
	if style == "openai-chat" {
		return []string{"default"}
	}
	if style == "anthropic-messages" {
		return []string{"off"}
	}
	return nil
}
func normalizeReasoning(profile *Profile) error {
	if profile.Reasoning == "" {
		levels := modelReasoningLevels(profile.APIStyle, profile.Model)
		if len(levels) == 0 {
			return ErrProfile
		}
		profile.Reasoning = levels[0]
	} else {
		profile.Reasoning = canonicalReasoning(profile.APIStyle, profile.Reasoning)
	}
	for _, level := range modelReasoningLevels(profile.APIStyle, profile.Model) {
		if level == profile.Reasoning {
			return nil
		}
	}
	return ErrProfile
}

// ReasoningLevels is the union of implemented options. Validation uses the
// individual protocol/model rules, never this aggregate list.
func ReasoningLevels() []string {
	return []string{"default", "off", "none", "low", "medium", "high", "xhigh", "max"}
}
