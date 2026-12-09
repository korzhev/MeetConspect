package repo

import (
	"context"
	"strings"

	"github.com/korzhev/meetconspect/internal/model"
	"github.com/korzhev/meetconspect/internal/service"
)

type MockSpeech struct{}

func (MockSpeech) Transcribe(ctx context.Context, upload model.Upload) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	switch upload.MediaType {
	case model.TextPlain:
		return strings.TrimSpace(string(upload.Content)), nil
	case model.AudioWAV, model.AudioMP3:
		return "The team agreed to share meeting notes and review action items next week.", nil
	default:
		return "", service.ErrProviderUnavailable
	}
}

type MockLLM struct{}

func (MockLLM) Summarize(ctx context.Context, transcript string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "Summary: " + excerpt(transcript), nil
}

func (MockLLM) Answer(ctx context.Context, _ string, materials []model.ChatMaterial) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(materials) == 0 {
		return "", service.ErrNoMaterial
	}
	return "From the meeting notes: " + excerpt(materials[0].Transcript), nil
}

func excerpt(text string) string {
	remaining := 240
	for offset := range text {
		if remaining == 0 {
			return text[:offset]
		}
		remaining--
	}
	return text
}
