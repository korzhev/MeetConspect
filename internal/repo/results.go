package repo

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/korzhev/meetconspect/internal/model"
	"github.com/korzhev/meetconspect/internal/service"
)

func (p *Postgres) List(ctx context.Context, userID string) ([]model.Meeting, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT m.id, m.created_at, j.status, a.body
		FROM meetings m JOIN meeting_jobs j ON j.meeting_id = m.id
		LEFT JOIN meeting_artifacts a ON a.meeting_id = m.id AND a.kind = 'summary'
		WHERE m.user_id = $1
		ORDER BY m.created_at DESC, m.id DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.Meeting, error) {
		var meeting model.Meeting
		err := row.Scan(&meeting.ID, &meeting.CreatedAt, &meeting.Status, &meeting.Summary)
		meeting.CreatedAt = meeting.CreatedAt.UTC()
		return meeting, err
	})
}

func (p *Postgres) Transcript(ctx context.Context, userID, meetingID string) (model.Transcript, error) {
	var result model.Transcript
	err := p.pool.QueryRow(ctx, `
		SELECT j.status, a.body
		FROM meetings m JOIN meeting_jobs j ON j.meeting_id = m.id
		LEFT JOIN meeting_artifacts a ON a.meeting_id = m.id AND a.kind = 'transcript'
		WHERE m.user_id = $1 AND m.id = $2
	`, userID, meetingID).Scan(&result.Status, &result.Text)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Transcript{}, service.ErrNotFound
	}
	return result, err
}

var searchEscapes = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

func (p *Postgres) Search(ctx context.Context, userID, query string) ([]model.SearchResult, error) {
	pattern := "%" + searchEscapes.Replace(query) + "%"
	rows, err := p.pool.Query(ctx, `
		WITH matching AS (
			SELECT DISTINCT ON (m.id) m.id, m.created_at, j.status, a.body
			FROM meetings m JOIN meeting_jobs j ON j.meeting_id = m.id
			JOIN meeting_artifacts a ON a.meeting_id = m.id
			WHERE m.user_id = $1 AND lower(a.body) LIKE lower($2) ESCAPE '!'
			ORDER BY m.id, (a.kind = 'transcript') DESC
		)
		SELECT id, created_at, status,
			substring(body FROM greatest(1, strpos(lower(body), lower($3)) - 64) FOR length($3) + 128)
		FROM matching
		ORDER BY created_at DESC, id DESC
	`, userID, pattern, query)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.SearchResult, error) {
		var result model.SearchResult
		err := row.Scan(&result.ID, &result.CreatedAt, &result.Status, &result.Fragment)
		result.CreatedAt = result.CreatedAt.UTC()
		return result, err
	})
}

func (p *Postgres) ChatContext(ctx context.Context, userID string, maxMeetings, maxCharacters int) ([]model.ChatMaterial, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT left(t.body, $3), left(coalesce(s.body, ''), $3)
		FROM meetings m
		JOIN meeting_artifacts t ON t.meeting_id = m.id AND t.kind = 'transcript'
		LEFT JOIN meeting_artifacts s ON s.meeting_id = m.id AND s.kind = 'summary'
		WHERE m.user_id = $1
		ORDER BY m.created_at DESC, m.id DESC
		LIMIT $2
	`, userID, maxMeetings, maxCharacters)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.ChatMaterial, error) {
		var material model.ChatMaterial
		err := row.Scan(&material.Transcript, &material.Summary)
		return material, err
	})
}
