package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

const Queue = "gemsnote.ai"
const TaskType = "gemsnote.ai.run"
const ReadyKey = "gemsnote:ai:worker:ready"

// RunWorker runs the AI mode independently of the mail worker. The database
// outbox is rescanned so a lost enqueue cannot strand a queued request.
func RunWorker(ctx context.Context, database *sql.DB, client *redis.Client, profiles Profiles, concurrency int) error {
	if concurrency < 1 || concurrency > 16 {
		return ErrTask
	}
	if err := client.Ping(ctx).Err(); err != nil {
		return errors.New("aiRedisUnavailable")
	}
	tasks := Tasks{DB: database, Limits: profiles.Limits}
	engine := Engine{Profiles: profiles, Tasks: tasks, Events: &Events{Redis: client}}
	queue := asynq.NewClientFromRedisClient(client)
	defer queue.Close()
	server := asynq.NewServerFromRedisClient(client, asynq.Config{Concurrency: concurrency, Queues: map[string]int{Queue: 1}, ShutdownTimeout: 10 * time.Second})
	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mux := asynq.NewServeMux()
	mux.HandleFunc(TaskType, func(taskCtx context.Context, task *asynq.Task) error {
		var payload struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(task.Payload(), &payload) != nil || !validIDs(payload.ID) {
			return asynq.SkipRetry
		}
		executeCtx, stop := context.WithCancel(taskCtx)
		defer stop()
		go func() {
			select {
			case <-workerCtx.Done():
				stop()
			case <-executeCtx.Done():
			}
		}()
		err := engine.Execute(executeCtx, payload.ID)
		if errors.Is(err, ErrTaskConflict) || errors.Is(err, ErrTaskNotFound) {
			return nil
		}
		if err != nil {
			log.Print("AI task interrupted or failed to persist; database recovery will reconcile it")
			return asynq.SkipRetry
		}
		return nil
	})
	if err := server.Start(mux); err != nil {
		return errors.New("aiWorkerStartFailed")
	}
	defer server.Shutdown()
	lastPrune := time.Time{}
	poll := func() {
		pollCtx, stop := context.WithTimeout(workerCtx, 5*time.Second)
		defer stop()
		if err := tasks.Sweep(pollCtx); err != nil {
			log.Print("AI database recovery unavailable")
			return
		}
		if time.Since(lastPrune) > time.Minute {
			if err := tasks.Prune(pollCtx); err != nil {
				log.Print("AI conversation retention cleanup unavailable")
			} else {
				lastPrune = time.Now()
			}
		}
		if err := engine.Events.PurgePending(pollCtx, database); err != nil {
			log.Print("AI event retention cleanup unavailable")
			return
		}
		rows, err := database.QueryContext(pollCtx, `SELECT id FROM ai_runs WHERE status='queued' ORDER BY created_at LIMIT 100`)
		if err != nil {
			log.Print("AI task outbox unavailable")
			return
		}
		ids := []string{}
		for rows.Next() {
			var id string
			if rows.Scan(&id) != nil {
				rows.Close()
				return
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return
		}
		for _, id := range ids {
			payload, _ := json.Marshal(struct {
				ID string `json:"id"`
			}{id})
			_, err = queue.EnqueueContext(pollCtx, asynq.NewTask(TaskType, payload), asynq.Queue(Queue), asynq.TaskID("ai:"+id), asynq.MaxRetry(0), asynq.Retention(24*time.Hour))
			if err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) {
				log.Print("AI task enqueue unavailable")
				return
			}
		}
		if err = client.Set(pollCtx, ReadyKey, "1", 15*time.Second).Err(); err != nil {
			log.Print("AI heartbeat unavailable")
		}
	}
	poll()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-workerCtx.Done():
			return nil
		case <-ticker.C:
			poll()
		}
	}
}
