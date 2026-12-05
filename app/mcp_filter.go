package app

import (
	"bytes"
	"io"
	"strings"

	"github.com/gemsnote/gemsnote/internal/mcp"
	"github.com/revel/revel"
)

// ParamsFilter eagerly buffers JSON, so controller-level length checks alone
// are too late. Bound MCP bodies before framework parsing, including chunked
// requests without Content-Length. All other routes keep their own limits.
func mcpRequestFilter(c *revel.Controller, filters []revel.Filter) {
	if c.Request == nil || c.Request.URL == nil || !(strings.HasPrefix(c.Request.URL.Path, "/api2/mcp/") || strings.HasPrefix(c.Request.URL.Path, "/api2/admin/mcp/")) {
		filters[0](c, filters[1:])
		return
	}
	reader := c.Request.GetBody()
	if reader == nil {
		filters[0](c, filters[1:])
		return
	}
	raw, err := io.ReadAll(io.LimitReader(reader, mcp.MaxResponseBytes+1))
	if closer, ok := reader.(io.Closer); ok {
		closer.Close()
	}
	if err != nil || len(raw) > mcp.MaxResponseBytes {
		c.Response.Status = 413
		c.Response.Out.Header().Set("Cache-Control", "no-store")
		applySecurityHeaders(c.Response.Out.Header(), c.Request.URL.Path, revel.HTTPSsl)
		c.Result = c.RenderJSON(map[string]interface{}{"Ok": false, "Msg": "mcpLimitExceeded"})
		return
	}
	c.Request.In = mcpBodyRequest{ServerRequest: c.Request.In, body: bytes.NewReader(raw)}
	filters[0](c, filters[1:])
}

type mcpBodyRequest struct {
	revel.ServerRequest
	body io.Reader
}

func (r mcpBodyRequest) Get(key int) (interface{}, error) {
	if key == revel.HTTP_BODY {
		return r.body, nil
	}
	return r.ServerRequest.Get(key)
}
