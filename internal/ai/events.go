package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

var ErrEventsExpired = errors.New("aiEventsExpired")
var ErrEventsUnavailable = errors.New("aiEventsUnavailable")

type Event struct {
	ID   string          `json:"id"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}
type Events struct{ Redis *redis.Client }

func eventKey(id string) string        { return "gemsnote:ai:events:" + id }
func deletedEventKey(id string) string { return "gemsnote:ai:events-deleted:" + id }

var appendEvent = redis.NewScript(`
if redis.call('EXISTS', KEYS[2]) == 1 then return '' end
local id = redis.call('XADD', KEYS[1], 'MAXLEN', '~', 2000, '*', 'type', ARGV[1], 'data', ARGV[2])
redis.call('EXPIRE', KEYS[1], 86400)
return id`)

var deleteEvents = redis.NewScript(`
redis.call('SET', KEYS[2], '1', 'EX', 86400)
redis.call('DEL', KEYS[1])
return 1`)

var acquireStream = redis.NewScript(`
local t = redis.call('TIME')
local now = t[1] * 1000 + math.floor(t[2] / 1000)
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now)
if redis.call('ZCARD', KEYS[1]) >= 8 then return 0 end
redis.call('ZADD', KEYS[1], now + 30000, ARGV[1])
redis.call('PEXPIRE', KEYS[1], 30000)
return 1`)

// Stream leases bound SQL polling and open connections across Web replicas.
// They outlive a 20 second response and expire even after a process crash.
func (s Events) AcquireStream(ctx context.Context, owner, lease string) error {
	if !validIDs(owner, lease) {
		return ErrTask
	}
	count, err := acquireStream.Run(ctx, s.Redis, []string{"gemsnote:ai:streams:" + owner}, lease).Int()
	if err != nil {
		return ErrEventsUnavailable
	}
	if count != 1 {
		return ErrTaskLimit
	}
	return nil
}

func (s Events) ReleaseStream(owner, lease string) {
	if !validIDs(owner, lease) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	s.Redis.ZRem(ctx, "gemsnote:ai:streams:"+owner, lease)
}

func cursorParts(cursor string) (uint64, uint64, bool) {
	parts := strings.Split(cursor, "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	a, e := strconv.ParseUint(parts[0], 10, 64)
	b, e2 := strconv.ParseUint(parts[1], 10, 64)
	return a, b, e == nil && e2 == nil
}
func ValidCursor(cursor string) bool { _, _, ok := cursorParts(cursor); return ok }
func older(a, b string) bool {
	a1, a2, _ := cursorParts(a)
	b1, b2, _ := cursorParts(b)
	return a1 < b1 || a1 == b1 && a2 < b2
}

func (s Events) Publish(ctx context.Context, id, kind string, data interface{}) error {
	if !validIDs(id) {
		return ErrTask
	}
	encoded, err := json.Marshal(data)
	if err != nil || len(encoded) > 65536 {
		return ErrTaskLimit
	}
	result, err := appendEvent.Run(ctx, s.Redis, []string{eventKey(id), deletedEventKey(id)}, kind, string(encoded)).Text()
	if err != nil {
		return ErrEventsUnavailable
	}
	if result == "" {
		return ErrTaskNotFound
	}
	return nil
}

// Purge atomically prevents late worker deltas from recreating deleted content.
// The marker contains no prompt or note content and expires after 24 hours.
func (s Events) Purge(ctx context.Context, id string) error {
	if !validIDs(id) {
		return ErrTask
	}
	if _, err := deleteEvents.Run(ctx, s.Redis, []string{eventKey(id), deletedEventKey(id)}).Result(); err != nil {
		return ErrEventsUnavailable
	}
	return nil
}

const EventCleanupSchema = `CREATE TABLE IF NOT EXISTS ai_event_deletions (
 run_id CHAR(24) PRIMARY KEY REFERENCES ai_runs(id) ON DELETE CASCADE,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now());`

// DeleteSession/Prune commit this outbox with SQL payload removal. Retrying
// after Redis failure or a worker crash never re-exposes content through APIs.
func (s Events) PurgePending(ctx context.Context, database *sql.DB) error {
	rows, err := database.QueryContext(ctx, `SELECT run_id FROM ai_event_deletions ORDER BY created_at,run_id LIMIT 100`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = s.Purge(ctx, id); err != nil {
			return err
		}
		if _, err = database.ExecContext(ctx, `DELETE FROM ai_event_deletions WHERE run_id=$1`, id); err != nil {
			return err
		}
	}
	return nil
}

// The caller authorizes the run before every read; Redis IDs are cursors, not
// credentials. A missing/trimmed stream requires recovery from the SQL snapshot.
func (s Events) Read(ctx context.Context, id, cursor string) ([]Event, error) {
	if !validIDs(id) || !ValidCursor(cursor) {
		return nil, ErrTask
	}
	first, err := s.Redis.XRangeN(ctx, eventKey(id), "-", "+", 1).Result()
	if err != nil {
		return nil, ErrEventsUnavailable
	}
	if cursor != "0-0" && (len(first) == 0 || older(cursor, first[0].ID)) {
		return nil, ErrEventsExpired
	}
	rows, err := s.Redis.XRangeN(ctx, eventKey(id), "("+cursor, "+", 100).Result()
	if err != nil {
		return nil, ErrEventsUnavailable
	}
	result := make([]Event, 0, len(rows))
	for _, row := range rows {
		kind, ok := row.Values["type"].(string)
		data, ok2 := row.Values["data"].(string)
		if !ok || !ok2 || !json.Valid([]byte(data)) {
			return nil, ErrEventsUnavailable
		}
		result = append(result, Event{ID: row.ID, Type: kind, Data: json.RawMessage(data)})
	}
	return result, nil
}
