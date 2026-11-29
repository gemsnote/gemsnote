package notefiles

import (
	"net/url"
	"regexp"
	"strings"
)

// Match whole URLs so a managed path embedded in a foreign URL cannot be
// mistaken for a relative link. This only rewrites text; it never fetches URLs.
var attachmentLink = regexp.MustCompile(`(?mi)(^|[\s"'(<=>])((?:https?://|//|/)[^\s"'<>)]*)`)

func RewriteAttachmentLinks(content string, ids map[string]string, siteOrigins ...string) string {
	return attachmentLink.ReplaceAllStringFunc(content, func(match string) string {
		parts := attachmentLink.FindStringSubmatch(match)
		prefix, original := parts[1], parts[2]
		encodedHTML := strings.Contains(original, "&amp;")
		u, err := url.Parse(strings.ReplaceAll(original, "&amp;", "&"))
		if err != nil || u.User != nil || u.Opaque != "" || u.Host != "" && !sameAttachmentSite(u, siteOrigins) {
			return match
		}
		var key string
		switch u.Path {
		case "/api2/attachments/download", "/attach/download":
			key = "attachId"
		case "/api2/file/getAttach", "/api/file/getAttach":
			key = "fileId"
		default:
			return match
		}
		query, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return match
		}
		changed := false
		for i, id := range query[key] {
			if replacement, exists := ids[strings.ToLower(id)]; exists {
				query[key][i] = replacement
				changed = true
			}
		}
		if !changed {
			return match
		}
		u.RawQuery = query.Encode()
		// A copied note should keep working through another configured origin.
		u.Scheme, u.Host = "", ""
		result := u.String()
		if encodedHTML {
			result = strings.ReplaceAll(result, "&", "&amp;")
		}
		return prefix + result
	})
}

func sameAttachmentSite(link *url.URL, sites []string) bool {
	for _, site := range sites {
		origin, err := url.Parse(site)
		if err != nil || origin.User != nil || origin.Opaque != "" || origin.Hostname() == "" || origin.Scheme != "http" && origin.Scheme != "https" {
			continue
		}
		if link.Scheme != "" && !strings.EqualFold(link.Scheme, origin.Scheme) || !strings.EqualFold(link.Hostname(), origin.Hostname()) {
			continue
		}
		scheme := link.Scheme
		if scheme == "" {
			scheme = origin.Scheme
		}
		port := func(u *url.URL, scheme string) string {
			if u.Port() != "" {
				return u.Port()
			}
			if strings.EqualFold(scheme, "https") {
				return "443"
			}
			return "80"
		}
		if port(link, scheme) == port(origin, origin.Scheme) {
			return true
		}
	}
	return false
}
