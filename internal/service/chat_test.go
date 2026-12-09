package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/korzhev/meetconspect/internal/model"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestChatUsesOwnerScopedMaterialsAndCapsProviderContext(t *testing.T) {
	store := commandStore{
		register: knownUser,
		materials: func(_ context.Context, owner string, limit, budget int) ([]model.ChatMaterial, error) {
			require.Equal(t, "alice", owner)
			require.Equal(t, 3, limit)
			require.Equal(t, 12000, budget)
			return []model.ChatMaterial{
				{Transcript: strings.Repeat("я", budget), Summary: "first summary"},
				{Transcript: "second"},
				{Transcript: "third"},
			}, nil
		},
	}
	llm := llmStub{answer: func(_ context.Context, question string, materials []model.ChatMaterial) (string, error) {
		require.Equal(t, "What happened?", question)
		require.Len(t, materials, 3)
		require.Equal(t, "second", materials[1].Transcript)
		require.Equal(t, "third", materials[2].Transcript)
		require.Equal(t, "first summary", materials[0].Summary)
		require.True(t, utf8.ValidString(materials[0].Transcript))
		var length int
		for _, item := range materials {
			length += utf8.RuneCountInString(item.Transcript) + utf8.RuneCountInString(item.Summary)
		}
		require.LessOrEqual(t, length, 12000)
		return "mock answer", nil
	}}
	commands := NewCommands(store, llm, time.Second, nil, zap.NewNop())
	answer, err := commands.Chat(t.Context(), "alice", "What happened?")
	require.NoError(t, err)
	require.Equal(t, "mock answer", answer)
}

func TestChatWithoutMaterialsNeverCallsLLM(t *testing.T) {
	store := commandStore{register: knownUser, materials: func(context.Context, string, int, int) ([]model.ChatMaterial, error) {
		return nil, nil
	}}
	commands := NewCommands(store, llmStub{}, time.Second, nil, zap.NewNop())
	_, err := commands.Chat(t.Context(), "alice", "What happened?")
	require.ErrorIs(t, err, ErrNoMaterial)
}

func oneMaterial(context.Context, string, int, int) ([]model.ChatMaterial, error) {
	return []model.ChatMaterial{{Transcript: "Share the notes."}}, nil
}

func TestChatDoesNotDisplayProviderInternals(t *testing.T) {
	store := commandStore{register: knownUser, materials: oneMaterial}
	llm := llmStub{answer: func(context.Context, string, []model.ChatMaterial) (string, error) {
		return "", errors.New("internal provider response")
	}}
	commands := NewCommands(store, llm, time.Second, nil, zap.NewNop())
	_, err := commands.Chat(t.Context(), "alice", "What happened?")
	require.ErrorIs(t, err, ErrProviderUnavailable)
	require.EqualError(t, err, "provider unavailable")
}

func TestChatEnforcesProviderTimeout(t *testing.T) {
	store := commandStore{register: knownUser, materials: oneMaterial}
	llm := llmStub{answer: func(ctx context.Context, _ string, _ []model.ChatMaterial) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}}
	commands := NewCommands(store, llm, time.Millisecond, nil, zap.NewNop())
	_, err := commands.Chat(t.Context(), "alice", "What happened?")
	require.ErrorIs(t, err, ErrProviderTimeout)
}

func TestChatHonorsCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store := commandStore{register: knownUser, materials: oneMaterial}
	llm := llmStub{answer: func(providerCtx context.Context, _ string, _ []model.ChatMaterial) (string, error) {
		cancel()
		return "", providerCtx.Err()
	}}
	commands := NewCommands(store, llm, time.Second, nil, zap.NewNop())
	_, err := commands.Chat(ctx, "alice", "What happened?")
	require.ErrorIs(t, err, context.Canceled)
}
