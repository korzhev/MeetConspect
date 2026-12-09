package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/korzhev/meetconspect/internal/model"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type speechFunc func(context.Context, model.Upload) (string, error)

func (f speechFunc) Transcribe(ctx context.Context, upload model.Upload) (string, error) {
	return f(ctx, upload)
}

type llmStub struct {
	LLM
	summarize func(context.Context, string) (string, error)
	answer    func(context.Context, string, []model.ChatMaterial) (string, error)
}

func (l llmStub) Summarize(ctx context.Context, transcript string) (string, error) {
	return l.summarize(ctx, transcript)
}

func (l llmStub) Answer(ctx context.Context, question string, materials []model.ChatMaterial) (string, error) {
	return l.answer(ctx, question, materials)
}

type workerEvent struct {
	id, stage, text string
	state           model.Status
}

type workerStore struct {
	queue  chan model.Job
	events chan workerEvent
	idle   chan struct{}
}

func (s workerStore) Claim(context.Context) (model.Job, error) {
	select {
	case job := <-s.queue:
		return job, nil
	default:
		select {
		case s.idle <- struct{}{}:
		default:
		}
		return model.Job{}, ErrNoJob
	}
}

func (workerStore) ConfirmClaim(context.Context, model.Job) (bool, error) {
	return false, nil
}

func (s workerStore) Advance(_ context.Context, id string, _, next model.Status, text string) error {
	s.events <- workerEvent{id: id, state: next, text: text}
	return nil
}

func (s workerStore) Fail(ctx context.Context, id string, prior model.Status, stage, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.events <- workerEvent{id: id, state: prior, stage: stage, text: text}
	return nil
}

func nextValue[T any](t *testing.T, values <-chan T) T {
	t.Helper()
	select {
	case value := <-values:
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for a worker event")
		var zero T
		return zero
	}
}

func launchWorkers(t *testing.T, store JobStore, speech Speech, llm LLM, options WorkerOptions) *Workers {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	workers := NewWorkers(store, speech, llm, options, zap.NewNop())
	workers.Start(ctx)
	t.Cleanup(func() {
		workers.StopClaims()
		cancel()
		nextValue(t, workers.Done())
	})
	return workers
}

func TestWorkerPoolWaitsForAFreeSlotAndPollsWithoutNotification(t *testing.T) {
	store := workerStore{make(chan model.Job, 3), make(chan workerEvent, 9), make(chan struct{}, 1)}
	started, release := make(chan string, 3), make(chan struct{})
	speech := speechFunc(func(ctx context.Context, upload model.Upload) (string, error) {
		started <- string(upload.Content)
		select {
		case <-release:
			return "transcript", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	llm := llmStub{summarize: func(context.Context, string) (string, error) { return "summary", nil }}
	launchWorkers(t, store, speech, llm, WorkerOptions{2, 10 * time.Millisecond, 3 * time.Second, time.Second, time.Second})
	nextValue(t, store.idle)
	for _, id := range []string{"first", "second", "third"} {
		store.queue <- model.Job{MeetingID: id, Upload: model.Upload{Content: []byte(id)}}
	}
	nextValue(t, started)
	nextValue(t, started)
	require.Len(t, store.queue, 1)
	close(release)
	require.Equal(t, "third", nextValue(t, started))
	for range 9 {
		nextValue(t, store.events)
	}
}

func TestWorkerStoresSuccessfulStagesInOrder(t *testing.T) {
	store := workerStore{make(chan model.Job, 1), make(chan workerEvent, 3), nil}
	store.queue <- model.Job{MeetingID: "meeting"}
	speech := speechFunc(func(context.Context, model.Upload) (string, error) { return "transcript", nil })
	llm := llmStub{summarize: func(_ context.Context, transcript string) (string, error) { return "summary of " + transcript, nil }}
	launchWorkers(t, store, speech, llm, WorkerOptions{1, time.Second, time.Second, time.Second, time.Second})
	require.Equal(t, workerEvent{id: "meeting", state: model.Transcribed, text: "transcript"}, nextValue(t, store.events))
	require.Equal(t, workerEvent{id: "meeting", state: model.Summarized, text: "summary of transcript"}, nextValue(t, store.events))
	require.Equal(t, workerEvent{id: "meeting", state: model.Completed}, nextValue(t, store.events))
}

func TestWorkerPersistsSpeechTimeoutWithLiveFinalizationContext(t *testing.T) {
	store := workerStore{make(chan model.Job, 1), make(chan workerEvent, 1), nil}
	store.queue <- model.Job{MeetingID: "meeting"}
	speech := speechFunc(func(ctx context.Context, _ model.Upload) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	launchWorkers(t, store, speech, nil, WorkerOptions{1, time.Second, time.Millisecond, time.Second, time.Second})
	require.Equal(t, workerEvent{"meeting", "speech", "speech: provider timed out", model.Processing}, nextValue(t, store.events))
}

func TestWorkerPersistsSpeechRateLimit(t *testing.T) {
	store := workerStore{make(chan model.Job, 1), make(chan workerEvent, 1), nil}
	store.queue <- model.Job{MeetingID: "meeting"}
	speech := speechFunc(func(context.Context, model.Upload) (string, error) { return "", ErrProviderRateLimited })
	launchWorkers(t, store, speech, nil, WorkerOptions{1, time.Second, time.Second, time.Second, time.Second})
	require.Equal(t, workerEvent{"meeting", "speech", "speech: provider rate limit exceeded", model.Processing}, nextValue(t, store.events))
}

func TestWorkerPersistsSummaryFailureAfterSavingTranscript(t *testing.T) {
	store := workerStore{make(chan model.Job, 1), make(chan workerEvent, 2), nil}
	store.queue <- model.Job{MeetingID: "meeting"}
	speech := speechFunc(func(context.Context, model.Upload) (string, error) { return "transcript", nil })
	llm := llmStub{summarize: func(context.Context, string) (string, error) { return "", ErrProviderUnavailable }}
	launchWorkers(t, store, speech, llm, WorkerOptions{1, time.Second, time.Second, time.Second, time.Second})
	require.Equal(t, model.Transcribed, nextValue(t, store.events).state)
	require.Equal(t, workerEvent{"meeting", "summary", "summary: provider unavailable", model.Transcribed}, nextValue(t, store.events))
}

type lostAdvanceAcknowledgment struct {
	JobStore
	advanced bool
}

func (s *lostAdvanceAcknowledgment) Advance(ctx context.Context, id string, from, to model.Status, artifact string) error {
	if to != model.Transcribed {
		return s.JobStore.Advance(ctx, id, from, to, artifact)
	}
	if s.advanced {
		return nil
	}
	s.advanced = true
	if err := s.JobStore.Advance(ctx, id, from, to, artifact); err != nil {
		return err
	}
	return errors.New("lost the database acknowledgment")
}

func TestWorkerContinuesAfterLosingStageWriteAcknowledgment(t *testing.T) {
	store := workerStore{make(chan model.Job, 1), make(chan workerEvent, 3), nil}
	store.queue <- model.Job{MeetingID: "meeting"}
	speech := speechFunc(func(context.Context, model.Upload) (string, error) { return "transcript", nil })
	llm := llmStub{summarize: func(context.Context, string) (string, error) { return "summary", nil }}
	launchWorkers(t, &lostAdvanceAcknowledgment{JobStore: store}, speech, llm,
		WorkerOptions{1, time.Second, time.Second, time.Second, time.Second})
	require.Equal(t, model.Transcribed, nextValue(t, store.events).state)
	require.Equal(t, model.Summarized, nextValue(t, store.events).state)
	require.Equal(t, model.Completed, nextValue(t, store.events).state)
}
