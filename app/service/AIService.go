package service

import (
	"context"
	"database/sql"
	"errors"
	"github.com/garyburd/redigo/redis"
	"github.com/gemsnote/gemsnote/internal/runtimeconfig"
	"strings"
	"sync"
	"time"

	"github.com/gemsnote/gemsnote/app/db"
	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/gemsnote/gemsnote/internal/mailqueue"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
)

var ErrAIUnavailable = errors.New("aiUnavailable")

// Recheck a stream's original credential without extending its lifetime.
// Initial middleware authorization alone cannot notice logout/revocation
// during a long-lived SSE response. The token is never placed in event data.
func AIIdentity(ctx context.Context, database *sql.DB, owner, token string) (bool, error) {
	if owner == "" || token == "" {
		return false, nil
	}
	var created, updated time.Time
	err := database.QueryRowContext(ctx, `SELECT s.created_time,s.updated_time FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.session_id=$1 AND s.user_id=$2 AND u.flag='A'`, storedSessionKey(token), owner).Scan(&created, &updated)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !sessionExpired(created, updated, configuredDuration("api.token.expires", defaultAPITokenIdleExpiry), configuredDuration("api.token.absolute.expires", defaultAPITokenAbsoluteExpiry)), nil
}

func AIEvents() (ai.Events, error) {
	client, err := mailqueue.NewRedis(mailRedisURL())
	if err != nil {
		return ai.Events{}, ErrAIUnavailable
	}
	return ai.Events{Redis: client}, nil
}

// ReserveAIProxy enforces only limits saved by this profile owner. Each paid
// provider request (including compaction) is counted; unlimited profiles skip
// Redis entirely. Active leases are renewed while a request is running.
func ReserveAIProxy(ctx context.Context, owner string, profile ai.Profile, run string) (func(), error) {
	l := profile.Limits
	if l.DailyRequests == 0 && l.ConcurrentRequests == 0 && l.MaxRounds == 0 {
		return func() {}, nil
	}
	c, err := mailConnect()
	if err != nil {
		return nil, ErrAIUnavailable
	}
	defer c.Close()
	lease := bson.NewObjectId().Hex()
	prefix := "gemsnote:ai:profile:" + owner + ":" + profile.ID
	active := prefix + ":active"
	daily := prefix + ":daily:" + time.Now().UTC().Format("20060102")
	round := prefix + ":run:" + run
	script := `redis.call('ZREMRANGEBYSCORE',KEYS[1],'-inf',ARGV[1]);
 if tonumber(ARGV[4])>0 and redis.call('ZCARD',KEYS[1])>=tonumber(ARGV[4]) then return -1 end;
 if tonumber(ARGV[5])>0 and tonumber(redis.call('GET',KEYS[2]) or '0')>=tonumber(ARGV[5]) then return -2 end;
 if tonumber(ARGV[6])>0 and tonumber(redis.call('GET',KEYS[3]) or '0')>=tonumber(ARGV[6]) then return -3 end;
 if tonumber(ARGV[4])>0 then redis.call('ZADD',KEYS[1],ARGV[2],ARGV[3]);redis.call('EXPIRE',KEYS[1],300) end;
 if tonumber(ARGV[5])>0 then redis.call('INCR',KEYS[2]);redis.call('EXPIRE',KEYS[2],172800) end;
 if tonumber(ARGV[6])>0 then redis.call('INCR',KEYS[3]);redis.call('EXPIRE',KEYS[3],172800) end;return 1`
	allowed, err := redis.Int(c.Do("EVAL", script, 3, active, daily, round, time.Now().Unix(), time.Now().Add(5*time.Minute).Unix(), lease, l.ConcurrentRequests, l.DailyRequests, l.MaxRounds))
	if err != nil {
		return nil, ErrAIUnavailable
	}
	switch allowed {
	case -1:
		return nil, ai.ErrConcurrency
	case -2:
		return nil, ai.ErrDailyQuota
	case -3:
		return nil, ai.ErrRoundQuota
	}
	if allowed != 1 {
		return nil, ErrAIUnavailable
	}
	stop := make(chan struct{})
	var once sync.Once
	if l.ConcurrentRequests > 0 {
		go func() {
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-stop:
					return
				case <-ticker.C:
					connection, err := mailConnect()
					if err == nil {
						connection.Do("EVAL", `if redis.call('ZSCORE',KEYS[1],ARGV[1]) then redis.call('ZADD',KEYS[1],ARGV[2],ARGV[1]);redis.call('EXPIRE',KEYS[1],300) end;return 1`, 1, active, lease, time.Now().Add(5*time.Minute).Unix())
						connection.Close()
					}
				}
			}
		}()
	}
	return func() {
		once.Do(func() {
			close(stop)
			if l.ConcurrentRequests > 0 {
				connection, err := mailConnect()
				if err == nil {
					defer connection.Close()
					connection.Do("ZREM", active, lease)
				}
			}
		})
	}, nil
}

func AIProfiles() (ai.Profiles, error) {
	if runtimeconfig.Value("GEMSNOTE_AI_ENABLED") != "true" {
		return ai.Profiles{}, ErrAIUnavailable
	}
	keys, err := ai.ParseKeyring(runtimeconfig.Value("GEMSNOTE_AI_KEYS"), runtimeconfig.Value("GEMSNOTE_AI_ACTIVE_KEY"))
	if err != nil {
		return ai.Profiles{}, ErrAIUnavailable
	}
	policy := ai.OutboundPolicy{Origins: strings.Fields(runtimeconfig.Value("GEMSNOTE_AI_ORIGINS")), PrivateOrigins: strings.Fields(runtimeconfig.Value("GEMSNOTE_AI_PRIVATE_ORIGINS")), AllowFakeIP: runtimeconfig.Value("GEMSNOTE_AI_ALLOW_FAKE_IP") == "true"}
	profiles, ok := db.AIProfiles(keys, policy)
	if !ok {
		return ai.Profiles{}, ErrAIUnavailable
	}
	return profiles, nil
}

func AICapabilities() map[string]interface{} {
	_, err := AIProfiles()
	// Task execution is advertised separately once the worker heartbeat exists.
	return map[string]interface{}{"Configured": err == nil, "Available": err == nil && AIAgentReady(), "APIStyles": ai.APIStyles(), "Protocols": ai.Protocols(), "ReasoningLevels": ai.ReasoningLevels(), "Tools": []string{"get_current_note", "propose_note_updates", "list_notebooks", "search_notes", "read_note", "propose_note_transfer"}, "Scopes": []string{"owned-current-note", "selected-owned-notebooks", "selected-shared-notes"}}
}

func AIAgentReady() bool {
	c, err := mailConnect()
	if err != nil {
		return false
	}
	defer c.Close()
	ready, err := redis.Bool(c.Do("EXISTS", ai.ReadyKey))
	return err == nil && ready
}

func AIApprove(ctx context.Context, owner, id, digest string, requestOrigins ...string) (ai.Run, error) {
	profiles, err := AIProfiles()
	if err != nil {
		return ai.Run{}, err
	}
	tasks := ai.Tasks{DB: profiles.DB, Limits: profiles.Limits}
	r, err := tasks.Get(ctx, owner, id)
	if err != nil {
		return ai.Run{}, err
	}
	// Repeated approval returns the durable committed result without needing
	// another history snapshot of the now modified note.
	if r.ProposalStatus == "approved" {
		return tasks.Approve(ctx, owner, id, digest, func(context.Context, *sql.Tx, string, ai.NoteSnapshot, ai.Proposal) (int, error) {
			return 0, ai.ErrTaskConflict
		})
	}
	copying := r.Proposal != nil && r.Proposal.Transfer != nil && r.Proposal.Transfer.Operation == "copy"
	if copying {
		if err = tasks.ReserveCopyFiles(ctx, owner, id, digest); err != nil {
			return ai.Run{}, err
		}
	}
	unlock := BeginNoteContentMutation()
	defer unlock()
	HistoryMutationMutex.Lock()
	defer HistoryMutationMutex.Unlock()
	var history info.EachHistory
	if !copying {
		sourceID := r.NoteID
		if r.Proposal != nil && r.Proposal.Transfer != nil {
			sourceID = r.Proposal.Transfer.Source.NoteID
		}
		var ok bool
		history, ok = (&NoteContentHistoryService{}).CurrentSnapshot(sourceID, owner)
		if !ok {
			return ai.Run{}, ai.ErrTaskNotFound
		}
	}
	return tasks.Approve(ctx, owner, id, digest, func(ctx context.Context, tx *sql.Tx, owner string, before ai.NoteSnapshot, after ai.Proposal) (int, error) {
		if after.Transfer != nil {
			if after.Transfer.Operation == "move" {
				return db.WriteAIMove(ctx, tx, owner, *after.Transfer, history)
			}
			limit := (&ConfigService{}).GetUploadSize("uploadAttachSize")
			maxBytes := ai.MaxTransferAttachmentBytes
			if limit > 0 && limit < float64(maxBytes)/float64(1024*1024) {
				maxBytes = int64(limit * 1024 * 1024)
			}
			origins := append([]string{(&ConfigService{}).GetSiteUrl()}, requestOrigins...)
			origins = append(origins, strings.Fields(runtimeconfig.Value("GEMSNOTE_AI_ATTACHMENT_ORIGINS"))...)
			return db.WriteAICopy(ctx, tx, owner, id, *after.Transfer, revel.BasePath, maxBytes, origins...)
		}
		return db.WriteAINote(ctx, tx, owner, before, after, history)
	})
}
