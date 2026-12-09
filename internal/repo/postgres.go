package repo

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/korzhev/meetconspect/internal/model"
	"github.com/korzhev/meetconspect/internal/service"
)

type Postgres struct {
	pool *pgxpool.Pool
}

func NewPostgres(pool *pgxpool.Pool) *Postgres {
	return &Postgres{pool: pool}
}

func (p *Postgres) Register(ctx context.Context, userID string) (bool, error) {
	result, err := p.pool.Exec(ctx, "INSERT INTO users (id) VALUES ($1) ON CONFLICT (id) DO NOTHING", userID)
	return result.RowsAffected() == 1, err
}

func (p *Postgres) Submit(ctx context.Context, userID string, upload model.Upload) (string, error) {
	id := strings.ToLower(rand.Text())
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO meetings (id, user_id) VALUES ($1, $2)", id, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO meeting_uploads (meeting_id, media_type, content) VALUES ($1, $2, $3)", id, upload.MediaType, upload.Content); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO meeting_jobs (meeting_id, status) VALUES ($1, 'created')", id)
		return err
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

func (p *Postgres) Status(ctx context.Context, userID, meetingID string) (model.MeetingStatus, error) {
	var result model.MeetingStatus
	err := p.pool.QueryRow(ctx, `
		SELECT m.id, m.created_at, j.status, j.changed_at, COALESCE(j.failure_reason, '')
		FROM meetings m JOIN meeting_jobs j ON j.meeting_id = m.id
		WHERE m.user_id = $1 AND m.id = $2
	`, userID, meetingID).Scan(&result.ID, &result.CreatedAt, &result.Status, &result.ChangedAt, &result.FailureReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.MeetingStatus{}, service.ErrNotFound
	}
	result.CreatedAt = result.CreatedAt.UTC()
	result.ChangedAt = result.ChangedAt.UTC()
	return result, err
}
