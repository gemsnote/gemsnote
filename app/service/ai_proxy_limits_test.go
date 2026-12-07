package service

import (
	"context"
	"os"
	"testing"

	"github.com/gemsnote/gemsnote/internal/ai"
	"gopkg.in/mgo.v2/bson"
)

func TestUnlimitedAIProfileNeedsNoRedisQuota(t *testing.T) {
	t.Setenv("GEMSNOTE_MAIL_REDIS_URL", "redis://127.0.0.1:1/0")
	release, err := ReserveAIProxy(context.Background(), bson.NewObjectId().Hex(), ai.Profile{ID: bson.NewObjectId().Hex()}, bson.NewObjectId().Hex())
	if err != nil {
		t.Fatal(err)
	}
	release()
}
func TestAIProxyProfileAdmission(t *testing.T) {
	const endpoint = "redis://127.0.0.1:16391/0"
	if os.Getenv("GEMSNOTE_AI_TEST_REDIS") != endpoint {
		t.Skip("requires disposable Redis on port 16391")
	}
	t.Setenv("GEMSNOTE_MAIL_REDIS_URL", endpoint)
	ctx := context.Background()
	owner := bson.NewObjectId().Hex()
	run := bson.NewObjectId().Hex()
	profile := ai.Profile{ID: bson.NewObjectId().Hex(), Limits: ai.ProfileLimits{DailyRequests: 3, ConcurrentRequests: 1, MaxRounds: 2}}
	release, err := ReserveAIProxy(ctx, owner, profile, run)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ReserveAIProxy(ctx, owner, profile, run); err != ai.ErrConcurrency {
		t.Fatal("concurrency", err)
	}
	release()
	release()
	second, err := ReserveAIProxy(ctx, owner, profile, run)
	if err != nil {
		t.Fatal(err)
	}
	second()
	if _, err = ReserveAIProxy(ctx, owner, profile, run); err != ai.ErrRoundQuota {
		t.Fatal("task quota", err)
	}
	third, err := ReserveAIProxy(ctx, owner, profile, bson.NewObjectId().Hex())
	if err != nil {
		t.Fatal(err)
	}
	third()
	if _, err = ReserveAIProxy(ctx, owner, profile, bson.NewObjectId().Hex()); err != ai.ErrDailyQuota {
		t.Fatal("daily quota", err)
	}
	// Other profiles/accounts cannot consume each other's allowance.
	profile.ID = bson.NewObjectId().Hex()
	other, err := ReserveAIProxy(ctx, owner, profile, run)
	if err != nil {
		t.Fatal(err)
	}
	other()
	different, err := ReserveAIProxy(ctx, bson.NewObjectId().Hex(), profile, run)
	if err != nil {
		t.Fatal(err)
	}
	different()
}
