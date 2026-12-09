CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA public;

CREATE TABLE users (
    id text PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE meetings (
    id text PRIMARY KEY,
    user_id text NOT NULL REFERENCES users(id),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX meetings_owner_recent ON meetings (user_id, created_at DESC, id DESC);
CREATE INDEX meetings_owner_id ON meetings (user_id, id);

CREATE TABLE meeting_uploads (
    meeting_id text PRIMARY KEY REFERENCES meetings(id) ON DELETE CASCADE,
    media_type text NOT NULL,
    content bytea NOT NULL CHECK (octet_length(content) > 0)
);

CREATE TABLE meeting_jobs (
    meeting_id text PRIMARY KEY REFERENCES meetings(id) ON DELETE CASCADE,
    status text NOT NULL CHECK (status IN ('created', 'processing', 'transcribed', 'summarized', 'completed', 'failed')),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    failure_stage text,
    failure_reason text,
    CHECK ((status = 'failed') = (failure_stage IS NOT NULL)),
    CHECK ((status = 'failed') = (failure_reason IS NOT NULL))
);

CREATE INDEX meeting_jobs_queue ON meeting_jobs (status, created_at, meeting_id);

CREATE TABLE meeting_artifacts (
    meeting_id text NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('transcript', 'summary')),
    body text NOT NULL CHECK (length(body) > 0),
    PRIMARY KEY (meeting_id, kind)
);

CREATE INDEX meeting_artifacts_body ON meeting_artifacts USING gin (lower(body) public.gin_trgm_ops);
