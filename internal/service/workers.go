package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/korzhev/meetconspect/internal/model"
	"go.uber.org/zap"
)

type WorkerOptions struct {
	Count               int
	PollInterval        time.Duration
	SpeechTimeout       time.Duration
	LLMTimeout          time.Duration
	FinalizationTimeout time.Duration
}

type Workers struct {
	store    JobStore
	speech   Speech
	llm      LLM
	options  WorkerOptions
	log      *zap.Logger
	wake     chan struct{}
	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

func NewWorkers(store JobStore, speech Speech, llm LLM, options WorkerOptions, log *zap.Logger) *Workers {
	return &Workers{
		store: store, speech: speech, llm: llm, options: options, log: log,
		wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
	}
}

func (w *Workers) Start(ctx context.Context) {
	var workers sync.WaitGroup
	for range w.options.Count {
		workers.Go(func() { w.run(ctx) })
	}
	go func() {
		workers.Wait()
		close(w.done)
	}()
}

func (w *Workers) Notify() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *Workers) StopClaims() {
	w.stopOnce.Do(func() { close(w.stop) })
}

func (w *Workers) Done() <-chan struct{} {
	return w.done
}

func (w *Workers) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.stop:
			return
		default:
		}
		// A claim admitted before shutdown can finish within its own deadline.
		claimCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), w.options.FinalizationTimeout)
		job, err := w.store.Claim(claimCtx)
		cancel()
		if err != nil && !errors.Is(err, ErrNoJob) {
			w.log.Warn("database operation failed", zap.String("operation", "claim job"), zap.String("meeting_id", job.MeetingID))
			if job.ClaimID != "" && w.confirmClaim(ctx, job) {
				err = nil
			}
		}
		if err == nil {
			w.log.Info("job status changed", zap.String("meeting_id", job.MeetingID), zap.String("status", string(model.Processing)))
			w.process(ctx, job)
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-w.stop:
			return
		case <-w.wake:
		case <-time.After(w.options.PollInterval):
		}
	}
}

func (w *Workers) confirmClaim(ctx context.Context, job model.Job) bool {
	for {
		checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), w.options.FinalizationTimeout)
		confirmed, err := w.store.ConfirmClaim(checkCtx, job)
		cancel()
		if err == nil {
			return confirmed
		}
		w.log.Warn("database operation failed", zap.String("operation", "confirm job claim"), zap.String("meeting_id", job.MeetingID))
		if ctx.Err() != nil {
			return false
		}
		select {
		case <-ctx.Done():
		case <-time.After(w.options.PollInterval):
		}
	}
}

func (w *Workers) process(ctx context.Context, job model.Job) {
	id := job.MeetingID
	if ctx.Err() != nil {
		w.fail(ctx, id, model.Processing, "shutdown", "shutdown: processing canceled")
		return
	}
	w.log.Info("speech provider called", zap.String("meeting_id", id))
	transcript, err := callProvider(ctx, w.options.SpeechTimeout, func(providerCtx context.Context) (string, error) {
		return w.speech.Transcribe(providerCtx, job.Upload)
	})
	if err != nil {
		w.failProvider(ctx, id, model.Processing, "speech", err)
		return
	}
	if !w.advance(ctx, id, model.Processing, model.Transcribed, transcript) {
		return
	}

	w.log.Info("LLM provider called", zap.String("meeting_id", id), zap.String("operation", "summarize"))
	summary, err := callProvider(ctx, w.options.LLMTimeout, func(providerCtx context.Context) (string, error) {
		return w.llm.Summarize(providerCtx, transcript)
	})
	if err != nil {
		w.failProvider(ctx, id, model.Transcribed, "summary", err)
		return
	}
	if !w.advance(ctx, id, model.Transcribed, model.Summarized, summary) {
		return
	}
	w.advance(ctx, id, model.Summarized, model.Completed, "")
}

func callProvider(ctx context.Context, timeout time.Duration, call func(context.Context) (string, error)) (string, error) {
	providerCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := providerCtx.Err(); err != nil {
		return "", providerError(err)
	}
	text, err := call(providerCtx)
	if providerCtx.Err() != nil {
		return "", providerError(providerCtx.Err())
	}
	if err != nil {
		return "", providerError(err)
	}
	if strings.TrimSpace(text) == "" || strings.ContainsRune(text, 0) {
		return "", ErrProviderUnavailable
	}
	return text, nil
}

func (w *Workers) advance(ctx context.Context, id string, from, to model.Status, artifact string) bool {
	var err error
	for range 2 {
		// A write already in progress can settle before shutdown finalizes the job.
		storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), w.options.FinalizationTimeout)
		err = w.store.Advance(storeCtx, id, from, to, artifact)
		cancel()
		if err == nil {
			w.log.Info("job status changed", zap.String("meeting_id", id), zap.String("status", string(to)))
			return true
		}
		w.log.Warn("database operation failed", zap.String("meeting_id", id), zap.String("operation", "advance job"))
		if errors.Is(err, ErrInvalidTransition) {
			break
		}
	}
	if ctx.Err() != nil {
		w.fail(ctx, id, from, "shutdown", "shutdown: processing canceled")
	} else if !errors.Is(err, ErrInvalidTransition) {
		w.fail(ctx, id, from, "persistence", "persistence: could not save processing progress")
	}
	return false
}

func (w *Workers) failProvider(ctx context.Context, id string, from model.Status, stage string, err error) {
	w.log.Warn("provider call failed", zap.String("meeting_id", id), zap.String("operation", stage), zap.String("reason", err.Error()))
	if ctx.Err() != nil {
		w.fail(ctx, id, from, "shutdown", "shutdown: processing canceled")
		return
	}
	w.fail(ctx, id, from, stage, stage+": "+err.Error())
}

func (w *Workers) fail(ctx context.Context, id string, from model.Status, stage, reason string) {
	finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), w.options.FinalizationTimeout)
	defer cancel()
	for attempt := range 3 {
		err := w.store.Fail(finalCtx, id, from, stage, reason)
		if err == nil {
			w.log.Info("job status changed", zap.String("meeting_id", id), zap.String("status", string(model.Failed)))
			return
		}
		if errors.Is(err, ErrInvalidTransition) || finalCtx.Err() != nil || attempt == 2 {
			break
		}
		select {
		case <-finalCtx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
	w.log.Error("database operation failed", zap.String("operation", "finalize failed job"), zap.String("meeting_id", id))
}
