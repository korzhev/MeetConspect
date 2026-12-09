package repo

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/korzhev/meetconspect/internal/model"
	"github.com/korzhev/meetconspect/internal/service"
	"github.com/korzhev/meetconspect/migration"
	"github.com/stretchr/testify/require"
)

func testDatabase(t *testing.T) (*pgxpool.Pool, context.Context) {
	t.Helper()
	dsn := os.Getenv("MEETCONSPECT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("set MEETCONSPECT_TEST_DB_DSN to run PostgreSQL integration tests")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(admin.Close)
	schema := "meetconspect_test_" + strings.ToLower(rand.Text())
	quotedSchema := pgx.Identifier{schema}.Sanitize()
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+quotedSchema)
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := admin.Exec(cleanup, "DROP SCHEMA "+quotedSchema+" CASCADE")
		require.NoError(t, err)
	})
	settings, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	settings.ConnConfig.RuntimeParams["search_path"] = quotedSchema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, settings)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, migration.Apply(ctx, pool))
	return pool, ctx
}

func TestMigrationsRetainExistingData(t *testing.T) {
	pool, ctx := testDatabase(t)
	_, err := pool.Exec(ctx, "INSERT INTO users (id) VALUES ('migration-user')")
	require.NoError(t, err)
	require.NoError(t, migration.Apply(ctx, pool))
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE id = 'migration-user'").Scan(&count))
	require.Equal(t, 1, count)
	var applied bool
	require.NoError(t, pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '002_job_claims.sql')").Scan(&applied))
	require.True(t, applied)
}

func TestMigrationsRejectMeetingWithoutOwner(t *testing.T) {
	pool, ctx := testDatabase(t)
	_, err := pool.Exec(ctx, "INSERT INTO meetings (id, user_id) VALUES ('orphan', 'missing')")
	var failure *pgconn.PgError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, "23503", failure.Code)
}

func TestConcurrentRegistrationCreatesOneUser(t *testing.T) {
	pool, ctx := testDatabase(t)
	store := NewPostgres(pool)
	type result struct {
		created bool
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for range 2 {
		go func() {
			<-start
			created, err := store.Register(ctx, "alice")
			results <- result{created, err}
		}()
	}
	close(start)
	first, second := <-results, <-results
	require.NoError(t, first.err)
	require.NoError(t, second.err)
	require.NotEqual(t, first.created, second.created)
}

func TestSubmitRollsBackMeetingAndUploadWhenJobInsertFails(t *testing.T) {
	pool, ctx := testDatabase(t)
	store := NewPostgres(pool)
	_, err := store.Register(ctx, "alice")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		ALTER TABLE meeting_jobs ADD CONSTRAINT test_reject_created CHECK (status <> 'created')
	`)
	require.NoError(t, err)
	_, err = store.Submit(ctx, "alice", model.Upload{MediaType: model.TextPlain, Content: []byte("test file")})
	require.Error(t, err)
	var meetings, uploads, jobs int
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM meetings), (SELECT count(*) FROM meeting_uploads), (SELECT count(*) FROM meeting_jobs)
	`).Scan(&meetings, &uploads, &jobs))
	require.Zero(t, meetings)
	require.Zero(t, uploads)
	require.Zero(t, jobs)
}

func TestSubmittedMeetingHasInitialStatusAndOwner(t *testing.T) {
	pool, ctx := testDatabase(t)
	store := NewPostgres(pool)
	_, err := store.Register(ctx, "alice")
	require.NoError(t, err)
	id, err := store.Submit(ctx, "alice", model.Upload{MediaType: model.TextPlain, Content: []byte("test file")})
	require.NoError(t, err)
	status, err := store.Status(ctx, "alice", id)
	require.NoError(t, err)
	require.Equal(t, id, status.ID)
	require.Equal(t, model.Created, status.Status)
	require.False(t, status.ChangedAt.Before(status.CreatedAt))
	_, err = store.Status(ctx, "bob", id)
	require.ErrorIs(t, err, service.ErrNotFound)
	_, err = store.Status(ctx, "alice", "missing")
	require.ErrorIs(t, err, service.ErrNotFound)
}

func createTestMeeting(t *testing.T, ctx context.Context, store *Postgres, owner, transcript string) string {
	t.Helper()
	_, err := store.Register(ctx, owner)
	require.NoError(t, err)
	id, err := store.Submit(ctx, owner, model.Upload{MediaType: model.TextPlain, Content: []byte(transcript)})
	require.NoError(t, err)
	return id
}

func TestClaimDoesNotGiveTwoWorkersTheSameJob(t *testing.T) {
	pool, ctx := testDatabase(t)
	store := NewPostgres(pool)
	id := createTestMeeting(t, ctx, store, "alice", "one queued job")
	type outcome struct {
		job model.Job
		err error
	}
	start := make(chan struct{})
	results := make(chan outcome, 2)
	for range 2 {
		go func() {
			<-start
			job, err := store.Claim(ctx)
			results <- outcome{job, err}
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	require.NoError(t, first.err)
	require.Equal(t, id, first.job.MeetingID)
	require.Equal(t, "one queued job", string(first.job.Upload.Content))
	require.ErrorIs(t, second.err, service.ErrNoJob)
}

func TestConfirmClaimWaitsForAnUnresolvedUpdate(t *testing.T) {
	pool, ctx := testDatabase(t)
	store := NewPostgres(pool)
	id := createTestMeeting(t, ctx, store, "alice", "one queued job")
	pending := model.Job{MeetingID: id, ClaimID: rand.Text()}
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, "UPDATE meeting_jobs SET status = 'processing', claim_id = $2 WHERE meeting_id = $1", id, pending.ClaimID)
	require.NoError(t, err)
	checkCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	_, err = store.ConfirmClaim(checkCtx, pending)
	cancel()
	require.ErrorIs(t, err, context.DeadlineExceeded)

	require.NoError(t, tx.Rollback(ctx))
	// The canceled check may release its row lock after the client receives the timeout.
	var current model.Job
	require.Eventually(t, func() bool {
		current, err = store.Claim(ctx)
		return err == nil
	}, time.Second, 10*time.Millisecond)
	require.Equal(t, id, current.MeetingID)
	confirmed, err := store.ConfirmClaim(ctx, pending)
	require.NoError(t, err)
	require.False(t, confirmed)
	confirmed, err = store.ConfirmClaim(ctx, current)
	require.NoError(t, err)
	require.True(t, confirmed)
}

func TestArtifactAndStateTransitionCommitTogether(t *testing.T) {
	pool, ctx := testDatabase(t)
	store := NewPostgres(pool)
	id := createTestMeeting(t, ctx, store, "alice", "source")
	_, err := store.Claim(ctx)
	require.NoError(t, err)

	require.Error(t, store.Advance(ctx, id, model.Processing, model.Transcribed, ""))
	status, err := store.Status(ctx, "alice", id)
	require.NoError(t, err)
	require.Equal(t, model.Processing, status.Status)
	require.NoError(t, store.Advance(ctx, id, model.Processing, model.Transcribed, "first transcript"))
	require.NoError(t, store.Advance(ctx, id, model.Processing, model.Transcribed, "first transcript"))
	require.ErrorIs(t, store.Advance(ctx, id, model.Processing, model.Transcribed, "replacement"), service.ErrInvalidTransition)
	require.NoError(t, store.Advance(ctx, id, model.Transcribed, model.Summarized, "first summary"))

	var transcript, summary string
	require.NoError(t, pool.QueryRow(ctx, "SELECT body FROM meeting_artifacts WHERE meeting_id = $1 AND kind = 'transcript'", id).Scan(&transcript))
	require.NoError(t, pool.QueryRow(ctx, "SELECT body FROM meeting_artifacts WHERE meeting_id = $1 AND kind = 'summary'", id).Scan(&summary))
	require.Equal(t, "first transcript", transcript)
	require.Equal(t, "first summary", summary)
}

func TestTerminalFailureStoresSafeReasonAndRetainsTranscript(t *testing.T) {
	pool, ctx := testDatabase(t)
	store := NewPostgres(pool)
	id := createTestMeeting(t, ctx, store, "alice", "source")
	_, err := store.Claim(ctx)
	require.NoError(t, err)
	require.NoError(t, store.Advance(ctx, id, model.Processing, model.Transcribed, "saved"))
	reason := "summary: provider timed out"
	require.NoError(t, store.Fail(ctx, id, model.Transcribed, "summary", reason))
	status, err := store.Status(ctx, "alice", id)
	require.NoError(t, err)
	require.Equal(t, model.Failed, status.Status)
	require.Equal(t, reason, status.FailureReason)
	require.NoError(t, store.Fail(ctx, id, model.Transcribed, "summary", reason))
	var transcript string
	require.NoError(t, pool.QueryRow(ctx, "SELECT body FROM meeting_artifacts WHERE meeting_id = $1 AND kind = 'transcript'", id).Scan(&transcript))
	require.Equal(t, "saved", transcript)
}
