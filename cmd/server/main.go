package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/korzhev/meetconspect/internal/config"
	"github.com/korzhev/meetconspect/internal/handler"
	"github.com/korzhev/meetconspect/internal/repo"
	"github.com/korzhev/meetconspect/internal/service"
	"github.com/korzhev/meetconspect/migration"
	"go.uber.org/zap"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	settings, err := config.LoadServer(config.ServerPath)
	if err != nil {
		return fmt.Errorf("load %s: %w", config.ServerPath, err)
	}
	level, err := zap.ParseAtomicLevel(settings.LogLevel)
	if err != nil {
		return err
	}
	logConfig := zap.NewProductionConfig()
	logConfig.Level = level
	logConfig.Sampling = nil
	log, err := logConfig.Build()
	if err != nil {
		return err
	}
	defer log.Sync()

	startup, cancelStartup := context.WithTimeout(ctx, 30*time.Second)
	defer cancelStartup()
	pool, err := pgxpool.New(startup, settings.DBDSN)
	if err != nil {
		log.Error("database operation failed", zap.String("operation", "configure pool"))
		return errors.New("invalid PostgreSQL connection settings")
	}
	defer pool.Close()
	var supportsUnicode bool
	err = pool.QueryRow(startup, "SELECT lower('А'::text) = 'а'").Scan(&supportsUnicode)
	if err != nil {
		return databaseStartupError(log, "connect", err)
	}
	if !supportsUnicode {
		return errors.New("PostgreSQL must use a Unicode-capable collation")
	}
	if err := migration.Apply(startup, pool); err != nil {
		return databaseStartupError(log, "apply migrations", err)
	}
	cancelStartup()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", settings.Address)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", settings.Address, err)
	}
	defer listener.Close()
	gin.SetMode(gin.ReleaseMode)
	store := repo.NewPostgres(pool)
	speech, llm := repo.MockSpeech{}, repo.MockLLM{}
	workers := service.NewWorkers(store, speech, llm, service.WorkerOptions{
		Count:               settings.Workers,
		PollInterval:        time.Duration(settings.PollMilliseconds) * time.Millisecond,
		SpeechTimeout:       settings.Speech.Timeout(),
		LLMTimeout:          settings.LLM.Timeout(),
		FinalizationTimeout: time.Duration(settings.FinalizationSeconds) * time.Second,
	}, log)
	commands := service.NewCommands(store, llm, settings.LLM.Timeout(), workers.Notify, log)
	routes := handler.New(commands, settings.MaxUploadBytes, settings.ConcurrentUploads, settings.Speech.Provider == "mock")
	return serve(ctx, listener, routes, workers, serverTimeouts{
		request: time.Duration(settings.RequestSeconds) * time.Second,
		drain:   time.Duration(settings.DrainSeconds) * time.Second,
	}, log)
}

func databaseStartupError(log *zap.Logger, operation string, err error) error {
	fields := []zap.Field{zap.String("operation", operation)}
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) {
		fields = append(fields, zap.String("sqlstate", postgresError.Code))
	}
	log.Error("database operation failed", fields...)
	return fmt.Errorf("PostgreSQL startup failed during %s, check the database settings and server log", operation)
}
