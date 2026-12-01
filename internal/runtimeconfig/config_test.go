package runtimeconfig

import (
	"github.com/revel/config"
	"github.com/revel/revel"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestMountedConfigSectionAndWorkerConnection(t *testing.T) {
	previous := revel.Config
	defer func() { revel.Config = previous }()
	for _, k := range []string{"GEMSNOTE_DB_URL", "GEMSNOTE_AI_KEYS", "GEMSNOTE_AI_ACTIVE_KEY", "GEMSNOTE_MAIL_REDIS_URL"} {
		t.Setenv(k, "")
	}
	p := filepath.Join(t.TempDir(), "app.conf")
	err := os.WriteFile(p, []byte("db.host=postgres\ndb.port=5432\ndb.dbname=gemsnote\ndb.username=user\ndb.password=p@ss#word\nmail.redis_url=redis://redis:6379/0\nai.keys={\"v1\":\"fixture\"}\nai.allow_fake_ip=true\n[prod]\nai.active_key=v1\n"), 0600)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := config.ReadDefault(p)
	if err != nil {
		t.Fatal(err)
	}
	revel.Config = config.NewContext()
	revel.Config.Raw().Merge(raw)
	revel.Config.SetSection("prod")
	if Value("GEMSNOTE_AI_KEYS") != `{"v1":"fixture"}` || Value("GEMSNOTE_AI_ACTIVE_KEY") != "v1" || Value("GEMSNOTE_MAIL_REDIS_URL") != "redis://redis:6379/0" {
		t.Fatal("config keys or section fallback not read")
	}
	if Value("GEMSNOTE_AI_ALLOW_FAKE_IP") != "true" {
		t.Fatal("fake-IP opt-in not read from mounted config")
	}
	u, err := url.Parse(PostgresURL())
	if err != nil {
		t.Fatal(err)
	}
	pwd, _ := u.User.Password()
	if u.Host != "postgres:5432" || pwd != "p@ss#word" {
		t.Fatal("database credentials were not encoded faithfully")
	}
	revel.Config.SetOption("db.url", "postgres://explicit/gemsnote?sslmode=require")
	if PostgresURL() != "postgres://explicit/gemsnote?sslmode=require" {
		t.Fatal("explicit database URL ignored")
	}
}
