package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/korzhev/meetconspect/internal/model"
	"github.com/stretchr/testify/require"
)

func TestTransitionAcceptsEachSuccessfulStage(t *testing.T) {
	require.True(t, CanTransition(model.Created, model.Processing))
	require.True(t, CanTransition(model.Processing, model.Transcribed))
	require.True(t, CanTransition(model.Transcribed, model.Summarized))
	require.True(t, CanTransition(model.Summarized, model.Completed))
}

func TestTransitionRejectsSkippedAndTerminalStages(t *testing.T) {
	require.False(t, CanTransition(model.Created, model.Transcribed))
	require.False(t, CanTransition(model.Completed, model.Failed))
	require.False(t, CanTransition(model.Failed, model.Processing))
	require.True(t, CanTransition(model.Transcribed, model.Failed))
}

func TestProviderErrorUsesSafeCategories(t *testing.T) {
	require.ErrorIs(t, providerError(fmt.Errorf("provider detail: %w", context.DeadlineExceeded)), ErrProviderTimeout)
	require.ErrorIs(t, providerError(fmt.Errorf("provider detail: %w", ErrProviderRateLimited)), ErrProviderRateLimited)
	require.ErrorIs(t, providerError(context.Canceled), context.Canceled)
	require.EqualError(t, providerError(errors.New("sensitive provider reply")), "provider unavailable")
}
