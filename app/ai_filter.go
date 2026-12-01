package app

import (
	"github.com/revel/revel"
	"strings"
)

// AI events flush through the native response writer. Wrapping this route in
// Revel's buffered compression writer can delay events or append gzip bytes.
func responseCompressionFilter(c *revel.Controller, filters []revel.Filter) {
	if c.Request != nil && c.Request.URL != nil && c.Request.Method == "POST" && c.Request.URL.Path == "/api2/ai/proxy" {
		filters[0](c, filters[1:])
		return
	}
	if c.Request != nil && c.Request.URL != nil && c.Request.Method == "GET" && strings.HasPrefix(c.Request.URL.Path, "/api2/ai/runs/") && strings.HasSuffix(c.Request.URL.Path, "/events") {
		filters[0](c, filters[1:])
		return
	}
	revel.CompressFilter(c, filters)
}
