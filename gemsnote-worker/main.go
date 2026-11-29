package main

import (
	"context"
	"database/sql"
	"flag"
	"github.com/gemsnote/gemsnote/internal/ai"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gemsnote/gemsnote/internal/mailqueue"
	"github.com/hibiken/asynq"
)

func main() {
	mode := flag.String("mode", "mail", "Worker mode: mail or ai (run as separate processes)")
	concurrency := flag.Int("concurrency", 2, "Maximum concurrent tasks in the selected mode")
	flag.Parse()
	if *concurrency < 1 || flag.NArg() != 0 {
		log.Fatal("usage: gemsnote-worker [-mode mail|ai] [-concurrency N]")
	}
	if *mode == "ai" {
		runAI(*concurrency)
		return
	}
	if *mode != "mail" {
		log.Fatal("unknown worker mode")
	}
	client, err := mailqueue.NewRedis(os.Getenv("GEMSNOTE_MAIL_REDIS_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()
	server := asynq.NewServerFromRedisClient(client, asynq.Config{
		Concurrency: *concurrency, Queues: map[string]int{mailqueue.Queue: 1}, ShutdownTimeout: 35 * time.Second,
		RetryDelayFunc: func(n int, _ error, _ *asynq.Task) time.Duration { return time.Duration(n+1) * 5 * time.Second },
	})
	mux := asynq.NewServeMux()
	mux.Handle(mailqueue.TaskType, &mailqueue.Handler{Redis: client})
	if err := server.Run(mux); err != nil {
		log.Fatal("gemsnote-worker stopped")
	}
}

func runAI(concurrency int) {
	if os.Getenv("GEMSNOTE_AI_ENABLED") != "true" {
		log.Fatal("AI is not enabled")
	}
	keys, err := ai.ParseKeyring(os.Getenv("GEMSNOTE_AI_KEYS"), os.Getenv("GEMSNOTE_AI_ACTIVE_KEY"))
	if err != nil {
		log.Fatal("AI encryption configuration invalid")
	}
	limits, err := ai.ParseLimits(os.Getenv("GEMSNOTE_AI_LIMITS"))
	if err != nil {
		log.Fatal("AI resource limits invalid")
	}
	url := os.Getenv("GEMSNOTE_DB_URL")
	if url == "" {
		log.Fatal("AI mode requires GEMSNOTE_DB_URL (PostgreSQL)")
	}
	database, err := sql.Open("postgres", url)
	if err != nil {
		log.Fatal("AI database configuration invalid")
	}
	defer database.Close()
	database.SetMaxOpenConns(concurrency + 3)
	database.SetMaxIdleConns(concurrency + 1)
	database.SetConnMaxLifetime(5 * time.Minute)
	redisClient, err := mailqueue.NewRedis(os.Getenv("GEMSNOTE_MAIL_REDIS_URL"))
	if err != nil {
		log.Fatal("AI Redis configuration invalid")
	}
	defer redisClient.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	policy := ai.OutboundPolicy{Origins: strings.Fields(os.Getenv("GEMSNOTE_AI_ORIGINS")), PrivateOrigins: strings.Fields(os.Getenv("GEMSNOTE_AI_PRIVATE_ORIGINS"))}
	if err = ai.RunWorker(ctx, database, redisClient, ai.Profiles{DB: database, Keys: keys, Policy: policy, Limits: limits}, concurrency); err != nil {
		log.Fatal("AI worker stopped; check database, Redis and AI configuration")
	}
}
