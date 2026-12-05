package service

import (
	"context"
	"os"
	"testing"

	"github.com/gemsnote/gemsnote/internal/mcp"
	"gopkg.in/mgo.v2/bson"
)

func TestMCPSharedAdmission(t *testing.T) {
	const endpoint = "redis://127.0.0.1:16392/0"
	if os.Getenv("GEMSNOTE_MCP_TEST_REDIS") != endpoint {
		t.Skip("requires isolated MCP Redis on port 16392")
	}
	t.Setenv("GEMSNOTE_MAIL_REDIS_URL", endpoint)
	t.Setenv("GEMSNOTE_MCP_LIMITS", `{"userConcurrency":2,"serviceConcurrency":2}`)
	owner, other, serviceID, call := bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex()
	ctx := context.Background()
	reserve := func(ctx context.Context, owner, service, id string) (func(), error) {
		limits, err := mcp.ParseLimits(os.Getenv("GEMSNOTE_MCP_LIMITS"))
		if err != nil {
			return nil, err
		}
		return reserveMCPSlots(ctx, owner, service, id, limits)
	}
	first, err := reserve(ctx, owner, serviceID, call)
	if err != nil {
		t.Fatal(err)
	}
	defer first()
	second, err := reserve(ctx, owner, serviceID, call)
	if err != nil {
		t.Fatal(err)
	}
	defer second()
	if _, err := reserve(ctx, other, serviceID, bson.NewObjectId().Hex()); err != mcp.ErrLimit {
		t.Fatal("service quota not shared", err)
	}
	second()
	third, err := reserve(ctx, other, serviceID, bson.NewObjectId().Hex())
	if err != nil {
		t.Fatal(err)
	}
	defer third()
	if _, err := reserve(ctx, owner, serviceID, bson.NewObjectId().Hex()); err != mcp.ErrLimit {
		t.Fatal("duplicate ID released another call's lease", err)
	}
	first()
	third()
	limitedService := bson.NewObjectId().Hex()
	limited := mcp.DefaultLimits().ForService(mcp.Service{Concurrency: 1, DailyCalls: 1})
	release, err := reserveMCPSlots(ctx, owner, limitedService, bson.NewObjectId().Hex(), limited)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reserveMCPSlots(ctx, other, limitedService, bson.NewObjectId().Hex(), limited); err != mcp.ErrLimit {
		t.Fatal("per-service quota ignored", err)
	}
	release()
	if _, err = reserveMCPSlots(ctx, other, limitedService, bson.NewObjectId().Hex(), limited); err != mcp.ErrLimit {
		t.Fatal("per-service daily quota ignored", err)
	}
	t.Setenv("GEMSNOTE_MCP_LIMITS", `{"userDailyCalls":1}`)
	if _, err := reserve(ctx, owner, serviceID, bson.NewObjectId().Hex()); err != mcp.ErrLimit {
		t.Fatal("daily limit", err)
	}
	t.Setenv("GEMSNOTE_MAIL_REDIS_URL", "redis://127.0.0.1:1/0")
	if _, err := reserve(ctx, owner, serviceID, bson.NewObjectId().Hex()); err != mcp.ErrUnavailable {
		t.Fatal("Redis outage allowed call", err)
	}
}
