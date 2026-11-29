package ai

import (
	"context"
	"os"
	"testing"

	"github.com/redis/go-redis/v9"
	"gopkg.in/mgo.v2/bson"
)

func TestEventsRedisRecovery(t *testing.T) {
	const endpoint = "redis://127.0.0.1:16391/0"
	if os.Getenv("GEMSNOTE_AI_TEST_REDIS") != endpoint {
		t.Skip("requires disposable AI Redis on port 16391")
	}
	options, _ := redis.ParseURL(endpoint)
	client := redis.NewClient(options)
	defer client.Close()
	events := Events{Redis: client}
	ctx := context.Background()
	id := bson.NewObjectId().Hex()
	defer client.Del(ctx, eventKey(id))
	defer client.Del(ctx, deletedEventKey(id))
	for _, text := range []string{"first", "珠玑"} {
		if err := events.Publish(ctx, id, "delta", map[string]string{"text": text}); err != nil {
			t.Fatal(err)
		}
	}
	batch, err := events.Read(ctx, id, "0-0")
	if err != nil || len(batch) != 2 {
		t.Fatal("events missing", err)
	}
	resumed, err := events.Read(ctx, id, batch[0].ID)
	if err != nil || len(resumed) != 1 || resumed[0].ID != batch[1].ID {
		t.Fatal("resume duplicates or loses events", err)
	}
	if ttl, err := client.TTL(ctx, eventKey(id)).Result(); err != nil || ttl <= 0 {
		t.Fatal("events lack TTL", err)
	}
	if err = client.XTrimMaxLen(ctx, eventKey(id), 1).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err = events.Read(ctx, id, batch[0].ID); err != ErrEventsExpired {
		t.Fatal("trimmed cursor accepted", err)
	}
	client.Del(ctx, eventKey(id))
	if _, err = events.Read(ctx, id, batch[1].ID); err != ErrEventsExpired {
		t.Fatal("expired stream accepted", err)
	}
	if _, err = events.Read(ctx, id, "token-not-a-cursor"); err != ErrTask {
		t.Fatal("invalid cursor accepted", err)
	}
	if err := events.Purge(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := events.Publish(ctx, id, "delta", map[string]string{"text": "late secret"}); err != ErrTaskNotFound {
		t.Fatal("late worker recreated deleted events", err)
	}
	if exists, err := client.Exists(ctx, eventKey(id)).Result(); err != nil || exists != 0 {
		t.Fatal("purged event payload retained", err)
	}
	owner := bson.NewObjectId().Hex()
	defer client.Del(ctx, "gemsnote:ai:streams:"+owner)
	var leases []string
	for i := 0; i < 8; i++ {
		lease := bson.NewObjectId().Hex()
		if err := events.AcquireStream(ctx, owner, lease); err != nil {
			t.Fatal("stream lease rejected", err)
		}
		leases = append(leases, lease)
	}
	if err := events.AcquireStream(ctx, owner, bson.NewObjectId().Hex()); err != ErrTaskLimit {
		t.Fatal("unbounded stream subscriptions", err)
	}
	events.ReleaseStream(owner, leases[0])
	if err := events.AcquireStream(ctx, owner, bson.NewObjectId().Hex()); err != nil {
		t.Fatal("released stream still counted", err)
	}
}
