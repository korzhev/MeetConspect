# Design

## Context

See [the proposal](proposal.md) for motivation. Both Go entry points are stubs. The migration package embeds `*.sql`, and the repository has no SQL migrations or implemented service, repository, or handler packages. Compose defines PostgreSQL, MinIO, and Kafka. The README requires a CLI, PostgreSQL, and a test mode that works without external providers. The repository conventions specify Go 1.26, Gin, and zap.

## Goals / Non-Goals

- **Goals.** Keep the CLI responsive while meeting processing continues, preserve every acknowledged submission, and make ownership and processing outcomes verifiable against PostgreSQL.
- **Non-goals.** Public or shared-host deployment, authentication infrastructure, and a distributed worker system are outside the local CLI design. See the proposal for optional product features.

## Decisions

### Use a long-running local server for the CLI

`cmd/cli` parses flags and commands, reads local files, and formats results. `cmd/server` owns the Gin listener, service wiring, migration startup, PostgreSQL pool, and worker lifecycle. Workers keep running after the CLI exits. An in-process CLI worker would tie background work to the command lifetime, and a separately invoked worker would add another process the operator has to coordinate.

The CLI uses a configurable server URL and sends the selected ID in `X-User-ID`. A global `--user-id` flag overrides the CLI configuration. The server binds only to loopback, defaults to `127.0.0.1:3000`, and validates the user ID on every command request. This is a trusted local ID-selection model. Repository queries enforce ownership by the selected ID, and any local caller who can select that ID acts as that user.

| CLI | Internal HTTP API | Result |
| --- | --- | --- |
| `load <path>` | `POST /v1/meetings` with one multipart file | `202` and the meeting ID after commit |
| `list` | `GET /v1/meetings` | Meeting ID, creation time, status, and summary when available |
| `status <id>` | `GET /v1/meetings/:id/status` | Meeting ID, creation time, status, latest status-change time, and safe failure text when applicable |
| `get <id>` | `GET /v1/meetings/:id/transcript` | Transcript, or a pending or unavailable error for an owned meeting |
| `find <keyword>` | `GET /v1/search?q=...` | Matching meeting ID, creation time, status, and text fragment |
| `chat <text>` | `POST /v1/chat` with a JSON question | Answer grounded in the selected user's materials |

The handler maps validation errors, unsupported files, missing meetings, provider failures, and temporary database failures to stable error codes and safe messages. Foreign and missing IDs use the same 404. The CLI keeps errors on stderr and exits unsuccessfully after a rejected command. Automatic registration satisfies the README's CLI form of `start`.

### Keep acceptance and job state in PostgreSQL

Use versioned SQL files under `migration/` and apply them before serving. Create users keyed by the caller-supplied ID, meetings with opaque IDs and a user foreign key, separate upload payload rows, one job per meeting, and one text artifact row per meeting and kind (`transcript` or `summary`). Jobs carry status, status-change time, and a safe failure reason. Use uniqueness and foreign keys to enforce relationships. Persist creation and transition times in UTC.

An upsert makes first use safe under concurrent requests. In a single transaction, create the meeting, store the bounded upload as `bytea`, and insert the job at `created`. Return the ID only after commit. Workers claim ready jobs directly from PostgreSQL. Kafka plus object storage would add coordination between database state, file storage, and queue publication for every accepted upload. PostgreSQL gives the first release a single commit boundary and an integration-test setup with one dependency.

Default to a 25 MiB file limit and a bounded admission limit of four concurrent upload bodies. Enforce the size on both sides and count bytes received on the server. Use Gin request body limits, a finite receive/write timeout, WAV and MP3 audio recognition, and non-empty UTF-8 `.txt` fixtures in mock speech mode. Close upload streams on every exit. Document how to run the local workflow with placeholder configuration and PostgreSQL alone.

### Separate command handling, providers, and worker lifetime

Keep transport validation and formatting in `internal/handler`, application decisions and dependency interfaces in `internal/service`, models in `internal/model`, and PostgreSQL and provider adapters in `internal/repo`. Put deterministic provider implementations behind configurable interfaces for speech transcription, LLM summarization, and LLM answers. Default both providers to mock. Real OpenAI-compatible adapters can implement the same contracts later. Reject invalid provider names at startup. Pass a request context through command operations and derive a separate timeout per provider call. Worker calls derive their context from server lifetime because an accepted job outlives its HTTP request.

Start a fixed pool of goroutines, with two workers by default. Each waits using a cancellable timer and claims at most one job at a time using an ordered PostgreSQL claim with `FOR UPDATE SKIP LOCKED` and a committed transition to `processing`. Use a buffered channel of capacity one to notify the pool after commits, with a periodic poll to cover missed notifications and queued work already in the database. No provider call holds an open transaction. Use guarded transitions so only the worker's expected previous state can be changed. Commit each artifact with its corresponding state transition, then mark the job `completed`. On provider error, store the stage and safe failure message with the `failed` transition. Retain any earlier committed result.

On shutdown, close admission for commands and claims, stop the listener and polling, and drain active work within a configured deadline. An already-admitted upload can commit while draining and leave a queued job for the next start. Cancel still-active provider calls when the deadline expires. Use a separate, short, bounded database context to finalize canceled or failed jobs even when their processing context has expired. Allow bounded retries of transient terminal-state writes and log exhausted writes with the job ID. Join workers and handlers before closing the pool, then flush zap.

### Scope reads and bound chat context

Put the owner predicate in each meeting query, joining jobs and artifacts through the owned meeting. Use a recent-meetings index by owner and creation time, ownership-aware lookup by ID, and a job index by status, creation time, and ID. Use parameterized literal substring search on text artifacts with PostgreSQL trigram indexes, escaping wildcard characters and using a Unicode-capable database collation. Return one row per meeting with a fragment centered on an actual match. Order lists and search results by creation time and meeting ID for stable results. Full-text ranking would change what counts as a match and belongs to a later change.

For `chat`, send bounded excerpts from up to three of the user's newest meetings with a transcript, including an available summary, up to a total context budget of 12,000 Unicode characters. Preserve the same deterministic order for ties and cap excerpt lengths at character boundaries. This works with the required command shape and gives predictable provider input. A meeting selector or ranked retrieval can be introduced separately. An owned meeting with a transcript remains usable after a later summarization failure.

## Risks / Trade-offs

- **Large uploads consume database storage and memory.** Enforce the admission and byte limits, keep payload rows separate from list and search queries, and keep the processing pool bounded. Revisit object storage if the local workload outgrows those limits.
- **The server trusts caller-supplied IDs.** Restrict the listener to loopback and document that the deployment requires trusted local clients. All data access uses owner-scoped queries.
- **An abrupt exit or a sustained database outage can interrupt job finalization.** On normal shutdown, keep the database available through terminal writes. Log any finalization failure that exhausts its bounded attempts so the affected job can be diagnosed. Recovery of claims after abrupt failure is a separate capability.
- **Recent context can miss an older meeting.** Use deterministic selection and document which materials the CLI sends for a question. Search remains available across all saved materials owned by the user.

## Migration Plan

1. Start PostgreSQL with a UTF-8 database and a migration role that can enable the trigram extension. Apply the initial embedded migration transactionally before the first server start, and verify a repeat startup leaves the existing schema and records intact.
2. Configure the loopback listener, PostgreSQL DSN, and mock providers. Smoke-test submission through completion, then run list, status, transcript retrieval, search, and chat for two user IDs.
3. To roll back the application, stop the server and retain the PostgreSQL data. For a disposable installation, reset the database only when an operator explicitly chooses to discard its contents.
