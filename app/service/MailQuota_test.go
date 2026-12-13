package service

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/garyburd/redigo/redis"
	"github.com/revel/config"
	"github.com/revel/revel"
)

func TestMailQuotaDefaultsAndConfiguration(t *testing.T) {
	previous := revel.Config
	t.Cleanup(func() { revel.Config = previous })
	revel.Config = nil
	if perIP, total := dailyMailLimits(); perIP != 3 || total != 20 {
		t.Fatalf("daily defaults: %d per IP, %d global", perIP, total)
	}
	revel.Config = config.NewContext()
	revel.Config.SetOption("mail.limit.daily_per_ip", "0")
	revel.Config.SetOption("mail.limit.daily_global", "42")
	if perIP, total := dailyMailLimits(); perIP != 0 || total != 42 {
		t.Fatalf("configured daily limits: %d per IP, %d global", perIP, total)
	}
	if mailQuotaIPKey("192.0.2.1") != mailQuotaIPKey("::ffff:192.0.2.1") ||
		mailQuotaIPKey("unknown") == mailQuotaTotalKey {
		t.Fatal("IP accounting did not normalize addresses or isolate missing IPs")
	}
}

func TestRedisSharedDailyMailQuota(t *testing.T) {
	url := os.Getenv("GEMSNOTE_MAIL_QUOTA_TEST_REDIS")
	if url == "" {
		t.Skip("set GEMSNOTE_MAIL_QUOTA_TEST_REDIS to a disposable Redis")
	}
	t.Setenv("GEMSNOTE_MAIL_REDIS_URL", url)
	previous := revel.Config
	t.Cleanup(func() { revel.Config = previous })
	revel.Config = nil

	const ip = "192.0.2.1"
	if err := reserveMail(ip, 2); err != nil {
		t.Fatal(err)
	}
	if err := reserveMail(ip, 2); !errors.Is(err, ErrMailDailyLimit) {
		t.Fatalf("oversized IP reservation returned %v", err)
	}
	if err := reserveMail("::ffff:192.0.2.1", 1); err != nil {
		t.Fatal(err)
	}
	if err := reserveMail(ip, 1); !errors.Is(err, ErrMailDailyLimit) {
		t.Fatalf("fourth same-IP send returned %v", err)
	}

	var accepted atomic.Int64
	var workers sync.WaitGroup
	for i := range 32 {
		workers.Go(func() {
			err := reserveMail(fmt.Sprintf("192.0.2.%d", i+2), 1)
			switch {
			case err == nil:
				accepted.Add(1)
			case errors.Is(err, ErrMailDailyLimit):
			default:
				t.Errorf("quota reservation: %v", err)
			}
		})
	}
	workers.Wait()
	if got := accepted.Load(); got != 17 {
		t.Fatalf("accepted %d additional sends with 17 global slots", got)
	}
	if err := reserveMail("", 1); !errors.Is(err, ErrMailDailyLimit) {
		t.Fatalf("internal send bypassed the global limit: %v", err)
	}

	c, err := mailConnect()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	expiry, err := redis.Int64(c.Do("EXPIRETIME", mailQuotaTotalKey))
	if err != nil || expiry <= 0 || expiry%86400 != 0 {
		t.Fatalf("global quota expires at %d, want UTC midnight: %v", expiry, err)
	}
	if ipExpiry, err := redis.Int64(c.Do("EXPIRETIME", mailQuotaIPKey(ip))); err != nil || ipExpiry != expiry {
		t.Fatalf("IP quota expires at %d, want %d: %v", ipExpiry, expiry, err)
	}
}
