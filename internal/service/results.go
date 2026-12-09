package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/korzhev/meetconspect/internal/model"
	"go.uber.org/zap"
)

const (
	maxChatMeetings   = 3
	maxChatCharacters = 12000
)

func (c *Commands) List(ctx context.Context, userID string) ([]model.Meeting, error) {
	if err := c.register(ctx, userID); err != nil {
		return nil, err
	}
	meetings, err := c.store.List(ctx, userID)
	if err != nil {
		return nil, c.databaseError(ctx, "list meetings", "", err)
	}
	return meetings, nil
}

func (c *Commands) Transcript(ctx context.Context, userID, meetingID string) (string, error) {
	if err := c.register(ctx, userID); err != nil {
		return "", err
	}
	transcript, err := c.store.Transcript(ctx, userID, meetingID)
	if err != nil {
		return "", c.databaseError(ctx, "read transcript", meetingID, err)
	}
	if transcript.Text != nil {
		return *transcript.Text, nil
	}
	if transcript.Status == model.Failed {
		return "", ErrTranscriptUnavailable
	}
	return "", ErrTranscriptPending
}

func (c *Commands) Search(ctx context.Context, userID, query string) ([]model.SearchResult, error) {
	query = strings.TrimSpace(query)
	if !validText(query, model.MaxSearchCharacters) {
		return nil, ErrInvalidInput
	}
	if err := c.register(ctx, userID); err != nil {
		return nil, err
	}
	results, err := c.store.Search(ctx, userID, query)
	if err != nil {
		return nil, c.databaseError(ctx, "search meetings", "", err)
	}
	return results, nil
}

func (c *Commands) Chat(ctx context.Context, userID, question string) (string, error) {
	question = strings.TrimSpace(question)
	if !validText(question, model.MaxQuestionCharacters) {
		return "", ErrInvalidInput
	}
	if err := c.register(ctx, userID); err != nil {
		return "", err
	}
	materials, err := c.store.ChatContext(ctx, userID, maxChatMeetings, maxChatCharacters)
	if err != nil {
		return "", c.databaseError(ctx, "read chat context", "", err)
	}
	if len(materials) == 0 {
		return "", ErrNoMaterial
	}
	materials = cappedMaterials(materials)
	c.log.Info("LLM provider called", zap.String("operation", "answer"))
	answer, err := callProvider(ctx, c.timeout, func(providerCtx context.Context) (string, error) {
		return c.llm.Answer(providerCtx, question, materials)
	})
	if err != nil {
		c.log.Warn("provider call failed", zap.String("operation", "answer"), zap.String("reason", err.Error()))
	}
	return answer, err
}

func validText(value string, maxCharacters int) bool {
	return value != "" && utf8.ValidString(value) && !strings.ContainsRune(value, 0) &&
		utf8.RuneCountInString(value) <= maxCharacters
}

func cappedMaterials(materials []model.ChatMaterial) []model.ChatMaterial {
	if len(materials) > maxChatMeetings {
		materials = materials[:maxChatMeetings]
	}
	result := make([]model.ChatMaterial, 0, len(materials))
	remaining := maxChatCharacters
	for i, item := range materials {
		share := remaining / (len(materials) - i)
		summary, summaryLength := limitText(item.Summary, share/3)
		transcript, transcriptLength := limitText(item.Transcript, share-summaryLength)
		result = append(result, model.ChatMaterial{Transcript: transcript, Summary: summary})
		remaining -= summaryLength + transcriptLength
	}
	return result
}

func limitText(value string, capacity int) (text string, characters int) {
	for offset := range value {
		if characters == capacity {
			return value[:offset], characters
		}
		characters++
	}
	return value, characters
}
