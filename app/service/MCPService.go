package service

import (
	"context"
	"time"

	"github.com/garyburd/redigo/redis"
	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/gemsnote/gemsnote/internal/mcp"
	"github.com/gemsnote/gemsnote/internal/runtimeconfig"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
)

func MCPStore() (mcp.Store, error) {
	if _, err := mcp.ParseLimits(runtimeconfig.Value("GEMSNOTE_MCP_LIMITS")); err != nil {
		return mcp.Store{}, mcp.ErrUnavailable
	}
	keys, err := ai.ParseKeyring(runtimeconfig.Value("GEMSNOTE_AI_KEYS"), runtimeconfig.Value("GEMSNOTE_AI_ACTIVE_KEY"))
	if err != nil {
		return mcp.Store{}, mcp.ErrUnavailable
	}
	s, ok := db.MCPStore(keys)
	if !ok {
		return mcp.Store{}, mcp.ErrUnavailable
	}
	return s, nil
}

func MCPCapabilities() map[string]interface{} {
	_, err := MCPStore()
	_, discoveryErr := MCPDiscoverySettings()
	return map[string]interface{}{"Configured": err == nil, "DiscoveryEnabled": err == nil && discoveryErr == nil, "Transport": "streamable-http", "Authentication": []string{"none", "bearer", "header"}}
}

func ReserveMCP(ctx context.Context, owner, service, id string) (func(), error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !bson.IsObjectIdHex(owner) || !bson.IsObjectIdHex(service) || !bson.IsObjectIdHex(id) {
		return nil, mcp.ErrInvalid
	}
	limits, err := mcp.ParseLimits(runtimeconfig.Value("GEMSNOTE_MCP_LIMITS"))
	if err != nil {
		return nil, mcp.ErrUnavailable
	}
	store, err := MCPStore()
	if err != nil {
		return nil, err
	}
	definition, _, err := store.AdminDetails(ctx, service)
	if err != nil {
		return nil, err
	}
	return reserveMCPSlots(ctx, owner, service, id, limits.ForService(definition))
}

func reserveMCPSlots(ctx context.Context, owner, service, id string, limits mcp.Limits) (func(), error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	c, err := mailConnect()
	if err != nil {
		return nil, mcp.ErrUnavailable
	}
	defer c.Close()
	userKey := "gemsnote:mcp:user:" + owner
	serviceKey := "gemsnote:mcp:service:" + service
	day := time.Now().UTC().Format("20060102")
	script := `for i=1,2 do redis.call('ZREMRANGEBYSCORE',KEYS[i],'-inf',ARGV[1]) end
if redis.call('ZCARD',KEYS[1])>=tonumber(ARGV[4]) or redis.call('ZCARD',KEYS[2])>=tonumber(ARGV[5]) or tonumber(redis.call('GET',KEYS[3]) or '0')>=tonumber(ARGV[6]) or tonumber(redis.call('GET',KEYS[4]) or '0')>=tonumber(ARGV[7]) then return 0 end
for i=1,2 do redis.call('ZADD',KEYS[i],ARGV[2],ARGV[3]);redis.call('EXPIRE',KEYS[i],120) end
for i=3,4 do redis.call('INCR',KEYS[i]);redis.call('EXPIRE',KEYS[i],172800) end
return 1`
	lease := owner + ":" + id + ":" + bson.NewObjectId().Hex()
	allowed, err := redis.Int(c.Do("EVAL", script, 4, userKey, serviceKey, userKey+":"+day, serviceKey+":"+day, time.Now().Unix(), time.Now().Add(mcp.DefaultTimeout+10*time.Second).Unix(), lease, limits.UserConcurrency, limits.ServiceConcurrency, limits.UserDailyCalls, limits.ServiceDailyCalls))
	if err != nil {
		return nil, mcp.ErrUnavailable
	}
	if allowed != 1 {
		return nil, mcp.ErrLimit
	}
	return func() {
		c, e := mailConnect()
		if e != nil {
			return
		}
		defer c.Close()
		c.Do("ZREM", userKey, lease)
		c.Do("ZREM", serviceKey, lease)
	}, nil
}

// Expired result bodies are removed even if deployment keys are unavailable.
// The cleanup path needs a database, but no decryption key or remote connection.
func StartMCPCleanup() {
	s, ok := db.MCPStore(ai.Keyring{})
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	revel.OnAppStop(cancel)
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			cleanup, stop := context.WithTimeout(ctx, 5*time.Second)
			err := s.Cleanup(cleanup)
			stop()
			if err != nil && ctx.Err() == nil {
				revel.AppLog.Warn("MCP receipt cleanup will retry")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// Preview shares the administrator's MCP quota without requiring a persisted service.
func ReserveMCPPreview(ctx context.Context, owner string) (func(), error) {
	if !bson.IsObjectIdHex(owner) {
		return nil, mcp.ErrInvalid
	}
	limits, err := mcp.ParseLimits(runtimeconfig.Value("GEMSNOTE_MCP_LIMITS"))
	if err != nil {
		return nil, mcp.ErrUnavailable
	}
	return reserveMCPSlots(ctx, owner, "preview:"+owner, bson.NewObjectId().Hex(), limits)
}
