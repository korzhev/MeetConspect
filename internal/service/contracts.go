package service

import (
	"context"
	"errors"

	"github.com/korzhev/meetconspect/internal/model"
)

var (
	ErrNotFound              = errors.New("meeting not found")
	ErrNoJob                 = errors.New("no queued job")
	ErrInvalidTransition     = errors.New("invalid job transition")
	ErrDatabase              = errors.New("database temporarily unavailable")
	ErrTranscriptPending     = errors.New("transcript is pending")
	ErrTranscriptUnavailable = errors.New("transcript is unavailable")
	ErrNoMaterial            = errors.New("no saved meeting material is available")
	ErrInvalidInput          = errors.New("invalid command input")

	// Providers return these categories or a standard context error.
	ErrProviderUnavailable = errors.New("provider unavailable")
	ErrProviderTimeout     = errors.New("provider timed out")
	ErrProviderRateLimited = errors.New("provider rate limit exceeded")
)

type MeetingStore interface {
	Register(ctx context.Context, userID string) (created bool, err error)
	Submit(ctx context.Context, userID string, upload model.Upload) (meetingID string, err error)
	Status(ctx context.Context, userID, meetingID string) (model.MeetingStatus, error)
	List(ctx context.Context, userID string) ([]model.Meeting, error)
	Transcript(ctx context.Context, userID, meetingID string) (model.Transcript, error)
	Search(ctx context.Context, userID, query string) ([]model.SearchResult, error)
	ChatContext(ctx context.Context, userID string, maxMeetings, maxCharacters int) ([]model.ChatMaterial, error)
}

type JobStore interface {
	// A job returned with an error identifies a claim whose commit must be confirmed.
	Claim(ctx context.Context) (model.Job, error)
	ConfirmClaim(ctx context.Context, job model.Job) (bool, error)
	Advance(ctx context.Context, meetingID string, from, to model.Status, artifact string) error
	Fail(ctx context.Context, meetingID string, from model.Status, stage, reason string) error
}

type Speech interface {
	Transcribe(ctx context.Context, upload model.Upload) (string, error)
}

type LLM interface {
	Summarize(ctx context.Context, transcript string) (string, error)
	Answer(ctx context.Context, question string, materials []model.ChatMaterial) (string, error)
}

func CanTransition(from, to model.Status) bool {
	switch from {
	case model.Created:
		return to == model.Processing
	case model.Processing:
		return to == model.Transcribed || to == model.Failed
	case model.Transcribed:
		return to == model.Summarized || to == model.Failed
	case model.Summarized:
		return to == model.Completed || to == model.Failed
	default:
		return false
	}
}

func providerError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, ErrProviderTimeout):
		return ErrProviderTimeout
	case errors.Is(err, ErrProviderRateLimited):
		return ErrProviderRateLimited
	default:
		return ErrProviderUnavailable
	}
}
