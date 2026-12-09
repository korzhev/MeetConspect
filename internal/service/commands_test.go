package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/korzhev/meetconspect/internal/model"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type commandStore struct {
	MeetingStore
	register   func(context.Context, string) (bool, error)
	submit     func(context.Context, string, model.Upload) (string, error)
	status     func(context.Context, string, string) (model.MeetingStatus, error)
	transcript func(context.Context, string, string) (model.Transcript, error)
	search     func(context.Context, string, string) ([]model.SearchResult, error)
	materials  func(context.Context, string, int, int) ([]model.ChatMaterial, error)
}

func (s commandStore) Transcript(ctx context.Context, owner, id string) (model.Transcript, error) {
	return s.transcript(ctx, owner, id)
}

func (s commandStore) Search(ctx context.Context, owner, query string) ([]model.SearchResult, error) {
	return s.search(ctx, owner, query)
}

func (s commandStore) ChatContext(ctx context.Context, owner string, limit, budget int) ([]model.ChatMaterial, error) {
	return s.materials(ctx, owner, limit, budget)
}

func knownUser(context.Context, string) (bool, error) { return false, nil }

func TestTranscriptDistinguishesPendingAndUnavailable(t *testing.T) {
	commands := NewCommands(commandStore{
		register: knownUser,
		transcript: func(_ context.Context, owner, id string) (model.Transcript, error) {
			if owner != "alice" {
				return model.Transcript{}, ErrNotFound
			}
			if id == "failed" {
				return model.Transcript{Status: model.Failed}, nil
			}
			return model.Transcript{Status: model.Processing}, nil
		},
	}, nil, time.Second, nil, zap.NewNop())
	_, err := commands.Transcript(t.Context(), "alice", "pending")
	require.ErrorIs(t, err, ErrTranscriptPending)
	_, err = commands.Transcript(t.Context(), "alice", "failed")
	require.ErrorIs(t, err, ErrTranscriptUnavailable)
	_, err = commands.Transcript(t.Context(), "bob", "failed")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestSearchForwardsLiteralQueryAndOwner(t *testing.T) {
	commands := NewCommands(commandStore{
		register: knownUser,
		search: func(_ context.Context, owner, query string) ([]model.SearchResult, error) {
			require.Equal(t, "alice", owner)
			require.Equal(t, "50%_growth", query)
			return []model.SearchResult{{ID: "found"}}, nil
		},
	}, nil, time.Second, nil, zap.NewNop())
	matches, err := commands.Search(t.Context(), "alice", " 50%_growth ")
	require.NoError(t, err)
	require.Equal(t, []model.SearchResult{{ID: "found"}}, matches)
	_, err = commands.Search(t.Context(), "alice", "  ")
	require.ErrorIs(t, err, ErrInvalidInput)
}

func (s commandStore) Register(ctx context.Context, owner string) (bool, error) {
	return s.register(ctx, owner)
}

func (s commandStore) Submit(ctx context.Context, owner string, upload model.Upload) (string, error) {
	return s.submit(ctx, owner, upload)
}

func (s commandStore) Status(ctx context.Context, owner, id string) (model.MeetingStatus, error) {
	return s.status(ctx, owner, id)
}

func TestSubmitRegistersOwnerAndNotifiesAfterStoreReturns(t *testing.T) {
	var events []string
	commands := NewCommands(commandStore{
		register: func(_ context.Context, owner string) (bool, error) {
			events = append(events, "register "+owner)
			return true, nil
		},
		submit: func(_ context.Context, owner string, upload model.Upload) (string, error) {
			events = append(events, "commit "+owner+" "+string(upload.Content))
			return "meeting-id", nil
		},
	}, nil, time.Second, func() { events = append(events, "notify") }, zap.NewNop())

	id, err := commands.Submit(t.Context(), "alice", model.Upload{MediaType: model.TextPlain, Content: []byte("recording")})
	require.NoError(t, err)
	require.Equal(t, "meeting-id", id)
	require.Equal(t, []string{"register alice", "commit alice recording", "notify"}, events)
}

func TestSubmitHidesDatabaseDetailsAndDoesNotNotifyOnFailure(t *testing.T) {
	notified := false
	core, logs := observer.New(zap.WarnLevel)
	commands := NewCommands(commandStore{
		register: func(context.Context, string) (bool, error) { return false, nil },
		submit: func(context.Context, string, model.Upload) (string, error) {
			return "", errors.New("internal database details")
		},
	}, nil, time.Second, func() { notified = true }, zap.New(core))

	_, err := commands.Submit(t.Context(), "alice", model.Upload{MediaType: model.TextPlain, Content: []byte("recording")})
	require.ErrorIs(t, err, ErrDatabase)
	require.EqualError(t, err, "database temporarily unavailable")
	require.False(t, notified)
	events := logs.FilterMessage("database operation failed").All()
	require.Len(t, events, 1)
	require.Equal(t, map[string]any{"operation": "submit meeting", "meeting_id": ""}, events[0].ContextMap())
}

func TestStatusForwardsOwnerAndReturnsSafeFailureReason(t *testing.T) {
	commands := NewCommands(commandStore{
		register: func(context.Context, string) (bool, error) { return false, nil },
		status: func(_ context.Context, owner, id string) (model.MeetingStatus, error) {
			if owner != "alice" || id != "abc" {
				return model.MeetingStatus{}, ErrNotFound
			}
			return model.MeetingStatus{ID: "abc", Status: model.Failed, FailureReason: "speech: provider unavailable"}, nil
		},
	}, nil, time.Second, nil, zap.NewNop())
	status, err := commands.Status(t.Context(), "alice", "abc")
	require.NoError(t, err)
	require.Equal(t, model.Failed, status.Status)
	require.Equal(t, "speech: provider unavailable", status.FailureReason)
	_, err = commands.Status(t.Context(), "bob", "abc")
	require.ErrorIs(t, err, ErrNotFound)
}
