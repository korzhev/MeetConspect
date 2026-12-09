package repo

import (
	"context"
	"crypto/rand"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/korzhev/meetconspect/internal/model"
	"github.com/korzhev/meetconspect/internal/service"
)

func (p *Postgres) Claim(ctx context.Context) (model.Job, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return model.Job{}, err
	}
	defer tx.Rollback(ctx)

	job := model.Job{ClaimID: rand.Text()}
	err = tx.QueryRow(ctx, `
		WITH next_job AS (
			SELECT meeting_id FROM meeting_jobs WHERE status = 'created'
			ORDER BY created_at, meeting_id LIMIT 1 FOR UPDATE SKIP LOCKED
		), claimed AS (
			UPDATE meeting_jobs j SET status = 'processing', changed_at = clock_timestamp(), claim_id = $1
			FROM next_job n WHERE j.meeting_id = n.meeting_id RETURNING j.meeting_id
		)
		SELECT c.meeting_id, u.media_type, u.content
		FROM claimed c JOIN meeting_uploads u ON u.meeting_id = c.meeting_id
	`, job.ClaimID).Scan(&job.MeetingID, &job.Upload.MediaType, &job.Upload.Content)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Job{}, service.ErrNoJob
	}
	if err != nil {
		return model.Job{}, err
	}
	return job, tx.Commit(ctx)
}

func (p *Postgres) ConfirmClaim(ctx context.Context, job model.Job) (bool, error) {
	var confirmed bool
	// Lock by meeting ID so a still-running commit settles before checking ownership.
	err := p.pool.QueryRow(ctx, `
		SELECT COALESCE(status = 'processing' AND claim_id = $2, false)
		FROM meeting_jobs WHERE meeting_id = $1 FOR SHARE
	`, job.MeetingID, job.ClaimID).Scan(&confirmed)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return confirmed, err
}

func (p *Postgres) Advance(ctx context.Context, meetingID string, from, to model.Status, artifact string) error {
	if !service.CanTransition(from, to) || to == model.Failed || to == model.Processing {
		return service.ErrInvalidTransition
	}
	var kind string
	switch to {
	case model.Transcribed:
		kind = "transcript"
	case model.Summarized:
		kind = "summary"
	}
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		result, err := tx.Exec(ctx, `
			UPDATE meeting_jobs SET status = $3, changed_at = clock_timestamp()
			WHERE meeting_id = $1 AND status = $2
		`, meetingID, from, to)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			// A retry after a lost acknowledgment must agree with the committed artifact.
			var alreadyAdvanced bool
			err := tx.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT FROM meeting_jobs j
					LEFT JOIN meeting_artifacts a ON a.meeting_id = j.meeting_id AND a.kind = $3
					WHERE j.meeting_id = $1 AND j.status = $2 AND ($3 = '' OR a.body = $4)
				)
			`, meetingID, to, kind, artifact).Scan(&alreadyAdvanced)
			if err != nil || alreadyAdvanced {
				return err
			}
			return service.ErrInvalidTransition
		}
		if kind != "" {
			_, err = tx.Exec(ctx, "INSERT INTO meeting_artifacts (meeting_id, kind, body) VALUES ($1, $2, $3)", meetingID, kind, artifact)
		}
		return err
	})
}

func (p *Postgres) Fail(ctx context.Context, meetingID string, from model.Status, stage, reason string) error {
	if !service.CanTransition(from, model.Failed) {
		return service.ErrInvalidTransition
	}
	result, err := p.pool.Exec(ctx, `
		UPDATE meeting_jobs SET status = 'failed', failure_stage = $3, failure_reason = $4,
			changed_at = clock_timestamp()
		WHERE meeting_id = $1 AND status = $2
	`, meetingID, from, stage, reason)
	if err != nil || result.RowsAffected() == 1 {
		return err
	}
	// A prior attempt may have committed before the connection failed.
	var alreadyRecorded bool
	err = p.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM meeting_jobs
			WHERE meeting_id = $1 AND status = 'failed' AND failure_stage = $2 AND failure_reason = $3)
	`, meetingID, stage, reason).Scan(&alreadyRecorded)
	if err != nil {
		return err
	}
	if !alreadyRecorded {
		return service.ErrInvalidTransition
	}
	return nil
}
