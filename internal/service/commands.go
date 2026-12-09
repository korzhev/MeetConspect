package service

import (
	"context"
	"errors"
	"time"

	"github.com/korzhev/meetconspect/internal/model"
	"go.uber.org/zap"
)

type Commands struct {
	store   MeetingStore
	llm     LLM
	timeout time.Duration
	notify  func()
	log     *zap.Logger
}

func NewCommands(store MeetingStore, llm LLM, timeout time.Duration, notify func(), log *zap.Logger) *Commands {
	return &Commands{store: store, llm: llm, timeout: timeout, notify: notify, log: log}
}

func (c *Commands) register(ctx context.Context, userID string) error {
	created, err := c.store.Register(ctx, userID)
	if err != nil {
		return c.databaseError(ctx, "register user", "", err)
	}
	if created {
		c.log.Info("user registered")
	}
	return nil
}

func (c *Commands) Submit(ctx context.Context, userID string, upload model.Upload) (string, error) {
	if err := c.register(ctx, userID); err != nil {
		return "", err
	}
	id, err := c.store.Submit(ctx, userID, upload)
	if err != nil {
		return "", c.databaseError(ctx, "submit meeting", "", err)
	}
	c.log.Info("meeting file uploaded", zap.String("meeting_id", id), zap.Int("bytes", len(upload.Content)))
	c.log.Info("processing job created", zap.String("meeting_id", id), zap.String("status", string(model.Created)))
	if c.notify != nil {
		c.notify()
	}
	return id, nil
}

func (c *Commands) Status(ctx context.Context, userID, meetingID string) (model.MeetingStatus, error) {
	if err := c.register(ctx, userID); err != nil {
		return model.MeetingStatus{}, err
	}
	result, err := c.store.Status(ctx, userID, meetingID)
	if err != nil {
		return model.MeetingStatus{}, c.databaseError(ctx, "read meeting status", meetingID, err)
	}
	return result, nil
}

func (c *Commands) databaseError(ctx context.Context, operation, meetingID string, err error) error {
	if errors.Is(err, ErrNotFound) {
		return ErrNotFound
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	c.log.Warn("database operation failed", zap.String("operation", operation), zap.String("meeting_id", meetingID))
	return ErrDatabase
}
