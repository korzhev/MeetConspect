package repo

import (
	"context"
	"sort"
	"testing"

	"github.com/korzhev/meetconspect/internal/model"
	"github.com/korzhev/meetconspect/internal/service"
	"github.com/stretchr/testify/require"
)

func transcribeTestMeeting(t *testing.T, ctx context.Context, store *Postgres, owner, text string) string {
	t.Helper()
	id := createTestMeeting(t, ctx, store, owner, text)
	job, err := store.Claim(ctx)
	require.NoError(t, err)
	require.Equal(t, id, job.MeetingID)
	require.NoError(t, store.Advance(ctx, id, model.Processing, model.Transcribed, text))
	return id
}

func completeTestMeeting(t *testing.T, ctx context.Context, store *Postgres, owner, transcript, summary string) string {
	t.Helper()
	id := transcribeTestMeeting(t, ctx, store, owner, transcript)
	require.NoError(t, store.Advance(ctx, id, model.Transcribed, model.Summarized, summary))
	require.NoError(t, store.Advance(ctx, id, model.Summarized, model.Completed, ""))
	return id
}

func TestListIncludesOwnerStatusesAndSummariesOnly(t *testing.T) {
	pool, ctx := testDatabase(t)
	store := NewPostgres(pool)
	completed := completeTestMeeting(t, ctx, store, "alice", "transcript", "short summary")
	completeTestMeeting(t, ctx, store, "bob", "private", "private")
	queued := createTestMeeting(t, ctx, store, "alice", "waiting")

	meetings, err := store.List(ctx, "alice")
	require.NoError(t, err)
	require.Len(t, meetings, 2)
	require.Equal(t, queued, meetings[0].ID)
	require.Equal(t, model.Created, meetings[0].Status)
	require.Nil(t, meetings[0].Summary)
	require.Equal(t, completed, meetings[1].ID)
	require.Equal(t, model.Completed, meetings[1].Status)
	require.Equal(t, "short summary", *meetings[1].Summary)
	empty, err := store.List(ctx, "new-user")
	require.NoError(t, err)
	require.Empty(t, empty)
}

func TestTranscriptIsScopedAndSurvivesSummaryFailure(t *testing.T) {
	pool, ctx := testDatabase(t)
	store := NewPostgres(pool)
	id := transcribeTestMeeting(t, ctx, store, "alice", "whole transcript")
	require.NoError(t, store.Fail(ctx, id, model.Transcribed, "summary", "could not summarize"))
	transcript, err := store.Transcript(ctx, "alice", id)
	require.NoError(t, err)
	require.Equal(t, model.Failed, transcript.Status)
	require.Equal(t, "whole transcript", *transcript.Text)
	_, err = store.Transcript(ctx, "bob", id)
	require.ErrorIs(t, err, service.ErrNotFound)
	_, err = store.Transcript(ctx, "alice", "unknown")
	require.ErrorIs(t, err, service.ErrNotFound)
}

func TestSearchMatchesLiteralCaseInsensitivePhraseForOwner(t *testing.T) {
	pool, ctx := testDatabase(t)
	store := NewPostgres(pool)
	id := completeTestMeeting(t, ctx, store, "alice", "Начало. БЮДЖЕТ НА 50%_Q4. Конец.", "Бюджет на 50%_Q4")
	completeTestMeeting(t, ctx, store, "alice", "бюджет на 50 процентов Q4", "other")
	completeTestMeeting(t, ctx, store, "bob", "бюджет на 50%_q4", "private notes")
	matches, err := store.Search(ctx, "alice", "бЮджет на 50%_q4")
	require.NoError(t, err)
	require.Len(t, matches, 1)
	require.Equal(t, id, matches[0].ID)
	require.Equal(t, model.Completed, matches[0].Status)
	require.Contains(t, matches[0].Fragment, "БЮДЖЕТ НА 50%_Q4")
	require.False(t, matches[0].CreatedAt.IsZero())
	empty, err := store.Search(ctx, "alice", "nonexistent")
	require.NoError(t, err)
	require.Empty(t, empty)
}

func TestChatContextUsesThreeNewestOwnedTranscriptsWithStableTies(t *testing.T) {
	pool, ctx := testDatabase(t)
	store := NewPostgres(pool)
	older := completeTestMeeting(t, ctx, store, "alice", "old", "old summary")
	completeTestMeeting(t, ctx, store, "bob", "private", "private")
	first := completeTestMeeting(t, ctx, store, "alice", "first", "one")
	second := completeTestMeeting(t, ctx, store, "alice", "second", "two")
	third := transcribeTestMeeting(t, ctx, store, "alice", "third")
	createTestMeeting(t, ctx, store, "alice", "waiting")
	_, err := pool.Exec(ctx, "UPDATE meetings SET created_at = '2000-01-01Z' WHERE id = ANY($1)", []string{first, second, third})
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "UPDATE meetings SET created_at = '1999-01-01Z' WHERE id = $1", older)
	require.NoError(t, err)

	materials, err := store.ChatContext(ctx, "alice", 3, 12000)
	require.NoError(t, err)
	require.Len(t, materials, 3)
	excerpts := map[string]model.ChatMaterial{first: {Transcript: "first", Summary: "one"},
		second: {Transcript: "second", Summary: "two"}, third: {Transcript: "third"}}
	ids := []string{first, second, third}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	require.Equal(t, []model.ChatMaterial{excerpts[ids[0]], excerpts[ids[1]], excerpts[ids[2]]}, materials)
}
