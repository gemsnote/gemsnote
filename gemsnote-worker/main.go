package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"

	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/gemsnote/gemsnote/internal/runtimeconfig"
	"github.com/revel/config"
	"github.com/revel/revel"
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
	mode := flag.String("mode", "mail", "Worker mode: mail, ai, or all (independent queues and concurrency pools)")
	concurrency := flag.Int("concurrency", 2, "Maximum concurrent tasks per mode")
	configPath := flag.String("config", "", "Application config (defaults to conf/app.conf when present)")
	runMode := flag.String("run-mode", "prod", "Configuration section")
	flag.Parse()
	path := *configPath
	if path == "" {
		if _, err := os.Stat("conf/app.conf"); err == nil {
			path = "conf/app.conf"
		}
	}
	if path != "" {
		raw, err := config.ReadDefault(path)
		if err != nil {
			log.Fatal("cannot read worker configuration")
		}
		revel.Config = config.NewContext()
		revel.Config.Raw().Merge(raw)
		revel.Config.SetSection(*runMode)
	}

	if *concurrency < 1 || *concurrency > 16 || flag.NArg() != 0 {
		log.Fatal("usage: gemsnote-worker [-mode mail|ai|all] [-concurrency 1..16]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch *mode {
	case "mail":
		err = runMail(ctx, *concurrency)
	case "ai":
		err = runAI(ctx, *concurrency)
	case "all":
		err = runWorkers(ctx, func(ctx context.Context) error { return runMail(ctx, *concurrency) }, func(ctx context.Context) error { return runAI(ctx, *concurrency) })
	default:
		log.Fatal("unknown worker mode")
	}
	if err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

// Stop every queue before exiting if one worker fails or the process is stopped.
func runWorkers(parent context.Context, workers ...func(context.Context) error) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	results := make(chan error, len(workers))
	for _, worker := range workers {
		go func(run func(context.Context) error) { results <- run(ctx) }(worker)
	}
	var failure error
	for range workers {
		err := <-results
		if failure == nil && err != nil && !errors.Is(err, context.Canceled) {
			failure = err
		}
		cancel()
	}
	return failure
}

func runMail(ctx context.Context, concurrency int) error {
	client, err := mailqueue.NewRedis(runtimeconfig.Value("GEMSNOTE_MAIL_REDIS_URL"))
	if err != nil {
		return errors.New("mail Redis configuration invalid")
	}
	defer client.Close()
	server := asynq.NewServerFromRedisClient(client, asynq.Config{
		Concurrency: concurrency, Queues: map[string]int{mailqueue.Queue: 1}, ShutdownTimeout: 35 * time.Second,
		RetryDelayFunc: func(n int, _ error, _ *asynq.Task) time.Duration { return time.Duration(n+1) * 5 * time.Second },
	})
	mux := asynq.NewServeMux()
	mux.Handle(mailqueue.TaskType, &mailqueue.Handler{Redis: client})
	if err := server.Start(mux); err != nil {
		return errors.New("mail worker start failed")
	}
	<-ctx.Done()
	server.Shutdown()
	return nil
}

func runAI(ctx context.Context, concurrency int) error {
	if runtimeconfig.Value("GEMSNOTE_AI_ENABLED") != "true" {
		return errors.New("AI is not enabled")
	}
	keys, err := ai.ParseKeyring(runtimeconfig.Value("GEMSNOTE_AI_KEYS"), runtimeconfig.Value("GEMSNOTE_AI_ACTIVE_KEY"))
	if err != nil {
		return errors.New("AI encryption configuration invalid")
	}
	limits, err := ai.ParseLimits(runtimeconfig.Value("GEMSNOTE_AI_LIMITS"))
	if err != nil {
		return errors.New("AI resource limits invalid")
	}
	url := runtimeconfig.PostgresURL()
	if url == "" {
		return errors.New("AI mode requires GEMSNOTE_DB_URL (PostgreSQL)")
	}
	database, err := sql.Open("postgres", url)
	if err != nil {
		return errors.New("AI database configuration invalid")
	}
	defer database.Close()
	database.SetMaxOpenConns(concurrency + 3)
	database.SetMaxIdleConns(concurrency + 1)
	database.SetConnMaxLifetime(5 * time.Minute)
	redisClient, err := mailqueue.NewRedis(runtimeconfig.Value("GEMSNOTE_MAIL_REDIS_URL"))
	if err != nil {
		return errors.New("AI Redis configuration invalid")
	}
	defer redisClient.Close()
	policy := ai.OutboundPolicy{Origins: strings.Fields(runtimeconfig.Value("GEMSNOTE_AI_ORIGINS")), PrivateOrigins: strings.Fields(runtimeconfig.Value("GEMSNOTE_AI_PRIVATE_ORIGINS")), AllowFakeIP: runtimeconfig.Value("GEMSNOTE_AI_ALLOW_FAKE_IP") == "true"}
	if err = ai.RunWorker(ctx, database, redisClient, ai.Profiles{DB: database, Keys: keys, Policy: policy, Limits: limits}, concurrency); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return errors.New("AI worker stopped; check database, Redis and AI configuration")
	}
	return nil
}
