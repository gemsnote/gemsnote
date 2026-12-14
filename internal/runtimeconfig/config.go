package runtimeconfig

import (
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/revel/revel"
	"net/url"
	"os"
	"strings"
)

// Existing environment overrides remain available for native deployments and tests.
// Compose deployments mount app.conf and need no application environment variables.
func Value(name string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	key := strings.TrimPrefix(name, "GEMSNOTE_")
	key = strings.ToLower(strings.ReplaceAll(key, "_", "."))
	if name == "GEMSNOTE_MAIL_REDIS_URL" {
		key = "mail.redis_url"
	}
	if name == "GEMSNOTE_AI_ACTIVE_KEY" {
		key = "ai.active_key"
	}
	if name == "GEMSNOTE_AI_PRIVATE_ORIGINS" {
		key = "ai.private_origins"
	}
	if name == "GEMSNOTE_MCP_ALLOW_FAKE_IP" {
		key = "mcp.allow_fake_ip"
	}
	if name == "GEMSNOTE_AI_ALLOW_FAKE_IP" {
		key = "ai.allow_fake_ip"
	}
	if name == "GEMSNOTE_AI_ATTACHMENT_ORIGINS" {
		key = "ai.attachment_origins"
	}
	if revel.Config != nil {
		value, _ := revel.Config.String(key)
		return value
	}
	return ""
}
func PostgresURL() string {
	if value := Value("GEMSNOTE_DB_URL"); value != "" {
		return value
	}
	if revel.Config == nil {
		return ""
	}
	get := func(key string) string { v, _ := revel.Config.String(key); return v }
	host := get("db.host")
	port := get("db.port")
	if host == "" {
		return ""
	}
	if port != "" {
		host += ":" + port
	}
	u := url.URL{Scheme: "postgres", Host: host, Path: "/" + get("db.dbname"), User: url.UserPassword(get("db.username"), get("db.password"))}
	q := url.Values{}
	q.Set("sslmode", "disable")
	u.RawQuery = q.Encode()
	return u.String()
}

func AIOutboundPolicy() ai.OutboundPolicy {
	modelProxy, _ := ai.ParseModelProxy(Value("GEMSNOTE_AI_PROXY_URL"))
	return ai.OutboundPolicy{
		Origins:        strings.Fields(Value("GEMSNOTE_AI_ORIGINS")),
		PrivateOrigins: strings.Fields(Value("GEMSNOTE_AI_PRIVATE_ORIGINS")),
		AllowFakeIP:    Value("GEMSNOTE_AI_ALLOW_FAKE_IP") == "true",
		ModelProxy:     modelProxy,
	}
}
