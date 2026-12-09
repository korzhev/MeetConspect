package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/korzhev/meetconspect/internal/handler"
	"github.com/korzhev/meetconspect/internal/handler/cli"
	"github.com/korzhev/meetconspect/internal/model"
	"github.com/korzhev/meetconspect/internal/repo"
	"github.com/korzhev/meetconspect/internal/service"
	"github.com/korzhev/meetconspect/migration"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type controlledSpeech struct {
	started chan struct{}
	release chan struct{}
}

func (s controlledSpeech) Transcribe(ctx context.Context, upload model.Upload) (string, error) {
	switch string(upload.Content) {
	case "meeting with controlled error":
		return "", errors.New("secret provider reply")
	case "Share the private fixture tomorrow.":
		close(s.started)
		select {
		case <-s.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return (repo.MockSpeech{}).Transcribe(ctx, upload)
}

func integrationStore(t *testing.T) *repo.Postgres {
	t.Helper()
	dsn := os.Getenv("MEETCONSPECT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("set MEETCONSPECT_TEST_DB_DSN to run PostgreSQL integration tests")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	name := pgx.Identifier{"meetconspect_e2e_" + strings.ToLower(rand.Text())}.Sanitize()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+name+" CASCADE")
		require.NoError(t, err)
		require.NoError(t, admin.Close(ctx))
	})
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+name)
	require.NoError(t, err)
	settings, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	settings.ConnConfig.RuntimeParams["search_path"] = name + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, settings)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, migration.Apply(ctx, pool))
	return repo.NewPostgres(pool)
}

type liveServer struct {
	address string
	cancel  context.CancelFunc
	done    chan struct{}
	err     error
}

func startIntegrationServer(t *testing.T, store *repo.Postgres, speech controlledSpeech, drain time.Duration, log *zap.Logger) *liveServer {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	running := &liveServer{address: "http://" + listener.Addr().String(), cancel: cancel, done: make(chan struct{})}
	llm := repo.MockLLM{}
	workers := service.NewWorkers(store, speech, llm, service.WorkerOptions{
		Count: 1, PollInterval: 10 * time.Millisecond, SpeechTimeout: 5 * time.Second,
		LLMTimeout: time.Second, FinalizationTimeout: time.Second,
	}, log)
	commands := service.NewCommands(store, llm, time.Second, workers.Notify, log)
	go func() {
		running.err = serve(ctx, listener, handler.New(commands, 1024, 4, true), workers,
			serverTimeouts{request: 3 * time.Second, drain: drain}, log)
		close(running.done)
	}()
	t.Cleanup(func() { running.stop(t) })
	return running
}

func (s *liveServer) stop(t *testing.T) {
	t.Helper()
	s.cancel()
	waitSignal(t, s.done)
	require.NoError(t, s.err)
}

func (s *liveServer) cli(t *testing.T, owner string, arguments ...string) (int, string, string) {
	t.Helper()
	args := append([]string{"--server-url", s.address, "--user-id", owner, "--timeout", "3s"}, arguments...)
	var output, diagnostic bytes.Buffer
	code := cli.Run(t.Context(), args, &output, &diagnostic)
	return code, strings.TrimSpace(output.String()), strings.TrimSpace(diagnostic.String())
}

func (s *liveServer) loadFixture(t *testing.T, owner, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "meeting notes.txt")
	require.NoError(t, os.WriteFile(path, []byte(text), 0600))
	code, id, diagnostic := s.cli(t, owner, "load", path)
	require.Zero(t, code, diagnostic)
	require.NotEmpty(t, id)
	return id
}

func awaitStatus(t *testing.T, store *repo.Postgres, owner, id string, want model.Status) {
	t.Helper()
	require.Eventually(t, func() bool {
		report, err := store.Status(t.Context(), owner, id)
		return err == nil && report.Status == want
	}, 4*time.Second, 10*time.Millisecond, "expected status %s", want)
}

func TestCLIWorkflowAgainstPostgreSQL(t *testing.T) {
	store := integrationStore(t)
	provider := controlledSpeech{started: make(chan struct{}), release: make(chan struct{})}
	core, logs := observer.New(zap.InfoLevel)
	server := startIntegrationServer(t, store, provider, time.Second, zap.New(core))
	id := server.loadFixture(t, "alice", "Share the private fixture tomorrow.")
	waitSignal(t, provider.started)
	code, output, diagnostic := server.cli(t, "alice", "status", id)
	require.Zero(t, code, diagnostic)
	require.Contains(t, output, `"status": "processing"`)
	close(provider.release)
	awaitStatus(t, store, "alice", id, model.Completed)

	code, output, diagnostic = server.cli(t, "alice", "list")
	require.Zero(t, code, diagnostic)
	require.Contains(t, output, "Summary: Share the private fixture tomorrow.")
	code, output, diagnostic = server.cli(t, "alice", "get", id)
	require.Zero(t, code, diagnostic)
	require.Equal(t, "Share the private fixture tomorrow.", output)
	code, output, diagnostic = server.cli(t, "alice", "find", "private fixture")
	require.Zero(t, code, diagnostic)
	require.Contains(t, output, id)
	code, output, diagnostic = server.cli(t, "alice", "chat", "When do we share it?")
	require.Zero(t, code, diagnostic)
	require.Contains(t, output, "Share the private fixture tomorrow.")

	code, output, diagnostic = server.cli(t, "bob", "list")
	require.Zero(t, code, diagnostic)
	require.JSONEq(t, `[]`, output)
	code, output, diagnostic = server.cli(t, "bob", "find", "private fixture")
	require.Zero(t, code, diagnostic)
	require.JSONEq(t, `[]`, output)
	code, _, diagnostic = server.cli(t, "bob", "get", id)
	require.Equal(t, 1, code)
	require.Equal(t, "meeting not found", diagnostic)
	code, _, diagnostic = server.cli(t, "bob", "status", id)
	require.Equal(t, 1, code)
	require.Equal(t, "meeting not found", diagnostic)
	code, _, diagnostic = server.cli(t, "bob", "chat", "What did Alice say?")
	require.Equal(t, 1, code)
	require.Equal(t, "no saved meeting material is available", diagnostic)

	failed := server.loadFixture(t, "bob", "meeting with controlled error")
	awaitStatus(t, store, "bob", failed, model.Failed)
	code, output, diagnostic = server.cli(t, "bob", "status", failed)
	require.Zero(t, code, diagnostic)
	require.Contains(t, output, "speech: provider unavailable")
	require.NotContains(t, output, "secret provider reply")
	server.stop(t)
	for _, event := range []string{"user registered", "meeting file uploaded", "processing job created",
		"job status changed", "speech provider called", "LLM provider called", "provider call failed", "server shutdown started"} {
		require.NotEmpty(t, logs.FilterMessage(event).All(), event)
	}
	for _, entry := range logs.All() {
		fields := fmt.Sprint(entry.ContextMap())
		require.NotContains(t, fields, "private fixture")
		require.NotContains(t, fields, "secret provider reply")
	}
}

func TestShutdownFinalizesCanceledJobAndLeavesQueuedJob(t *testing.T) {
	store := integrationStore(t)
	provider := controlledSpeech{started: make(chan struct{}), release: make(chan struct{})}
	server := startIntegrationServer(t, store, provider, 25*time.Millisecond, zap.NewNop())
	active := server.loadFixture(t, "alice", "Share the private fixture tomorrow.")
	waitSignal(t, provider.started)
	queued := server.loadFixture(t, "alice", "queued fixture")
	server.stop(t)
	report, err := store.Status(t.Context(), "alice", active)
	require.NoError(t, err)
	require.Equal(t, model.Failed, report.Status)
	require.Equal(t, "shutdown: processing canceled", report.FailureReason)
	report, err = store.Status(t.Context(), "alice", queued)
	require.NoError(t, err)
	require.Equal(t, model.Created, report.Status)
}

type lostClaimAcknowledgment struct {
	*repo.Postgres
	lost                   chan string
	remainingCheckFailures int
}

func (s *lostClaimAcknowledgment) Claim(ctx context.Context) (model.Job, error) {
	job, err := s.Postgres.Claim(ctx)
	if err == nil && s.lost != nil {
		s.lost <- job.MeetingID
		s.lost = nil
		return job, io.ErrUnexpectedEOF
	}
	return job, err
}

func (s *lostClaimAcknowledgment) ConfirmClaim(ctx context.Context, job model.Job) (bool, error) {
	if s.remainingCheckFailures > 0 {
		s.remainingCheckFailures--
		return false, io.ErrUnexpectedEOF
	}
	return s.Postgres.ConfirmClaim(ctx, job)
}

func TestWorkerRecoversAfterLosingClaimAcknowledgment(t *testing.T) {
	store := integrationStore(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := store.Register(ctx, "alice")
	require.NoError(t, err)
	first, err := store.Submit(ctx, "alice", model.Upload{MediaType: model.TextPlain, Content: []byte("first meeting")})
	require.NoError(t, err)

	lost := make(chan string, 1)
	claims := &lostClaimAcknowledgment{Postgres: store, lost: lost, remainingCheckFailures: 2}
	workers := service.NewWorkers(claims, repo.MockSpeech{}, repo.MockLLM{}, service.WorkerOptions{
		Count: 1, PollInterval: 10 * time.Millisecond, SpeechTimeout: time.Second,
		LLMTimeout: time.Second, FinalizationTimeout: time.Second,
	}, zap.NewNop())
	workers.Start(ctx)
	t.Cleanup(func() {
		workers.StopClaims()
		cancel()
		waitSignal(t, workers.Done())
	})
	select {
	case id := <-lost:
		require.Equal(t, first, id)
	case <-time.After(time.Second):
		t.Fatal("worker did not claim the first job")
	}

	second, err := store.Submit(ctx, "alice", model.Upload{MediaType: model.TextPlain, Content: []byte("second meeting")})
	require.NoError(t, err)
	awaitStatus(t, store, "alice", second, model.Completed)
	report, err := store.Status(ctx, "alice", first)
	require.NoError(t, err)
	require.Equal(t, model.Completed, report.Status, "both jobs should complete after the transient error")
}
