package notefiles

import (
	"regexp"
	"strings"
)

var imageReference = regexp.MustCompile(`(?:outputImage|getImage)\?fileId=([a-fA-F0-9]{24})(?:[^a-fA-F0-9]|$)`)

// ImageIDs identifies local image references used by both legacy and API2 URLs.
// Callers must still check ownership before recording or exposing each file.
// The index is only membership; removing a reference never deletes file bytes.
func ImageIDs(cover, content string) []string {
	matches := imageReference.FindAllStringSubmatch(cover+"\n"+content, -1)
	result := make([]string, 0, len(matches))
	seen := make(map[string]bool, len(matches))
	for _, match := range matches {
		id := strings.ToLower(match[1])
		if !seen[id] {
			result = append(result, id)
			seen[id] = true
		}
	}
	return result
}
