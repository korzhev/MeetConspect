# Tasks

Use the [design](design.md) for component boundaries and the [submission](specs/meeting-submission/spec.md), [processing](specs/meeting-processing/spec.md), and [results](specs/meeting-results/spec.md) specs for expected behavior. Place Go tests beside the code they exercise and use individual `testing` and Testify tests. Apply `gofmt` to changed Go files.

## 1. Configuration and PostgreSQL

- [x] 1.1 Add server and CLI settings in `internal/config`. Load server overrides from `cmd/server/config.json` and CLI overrides from flags, with a configured user ID available as a fallback. Set and validate the loopback address, DSN, upload and worker limits, operation and shutdown deadlines, and mock providers. Update `cmd/server/sample.config.json` with placeholder values. Verify the package tests cover precedence, defaults, unsupported provider names, invalid limits, and non-loopback listen addresses.
- [x] 1.2 Create embedded SQL for users, meetings, upload payloads, jobs, and text artifacts. Add uniqueness constraints, foreign keys, and the owner, queue, and text indexes from the design. Add a migration runner and a PostgreSQL test harness that isolates test data and uses a dedicated `MEETCONSPECT_TEST_DB_DSN`. Verify clean installation, repeat installation with data retained, and rejection of invalid relationships in repository integration tests.
- [x] 1.3 Define the meeting, upload, artifact, and status types in `internal/model` and application interfaces, transition rules, and error categories in `internal/service`. Add a safe error mapping contract for the handler. Verify service unit tests cover allowed status transitions and terminal states.

## 2. Submission and Status

- [x] 2.1 Implement user registration and upload acceptance in `internal/repo` and `internal/service`. Upsert the selected user, commit the meeting, payload, and initial job together, and notify workers after commit. Verify concurrent first requests produce a single user and a database error before commit leaves no partial meeting, payload, or job. Unit-test service calls and error propagation.
- [x] 2.2 Add the scoped status query and `GET /v1/meetings/:id/status` handler, including creation and latest status-change times and a safe error for failed jobs. Verify terminal errors and timestamps are returned to the owner, and unknown and foreign IDs have the same response.
- [x] 2.3 Implement `POST /v1/meetings` with identity validation, bounded multipart admission, WAV and MP3 recognition, and UTF-8 text fixtures in mock speech mode. Verify tests accept supported types with `202`, reject an empty, unsupported, or oversized file, handle a canceled request, and release the upload slot on an early failure.

## 3. Providers and Background Processing

- [x] 3.1 Implement configurable deterministic speech and LLM adapters in `internal/repo`. Verify mock speech returns a prepared transcript from a supported fixture, mock summarization returns a reproducible summary, and mock answers are reproducible from the supplied local context. Run provider tests with network requests disabled.
- [x] 3.2 Implement transactional job claims and guarded state changes in `internal/repo`, committing each saved artifact with its stage state and any error with `failed`. Verify PostgreSQL tests cover simultaneous claims, artifact/state rollback, a failed update recording its safe reason, and a stale or duplicate transition leaving committed artifacts intact.
- [x] 3.3 Implement the fixed worker pool and processing service, including channel notification, cancellable polling, per-stage deadlines, and bounded terminal writes with a separate context. Verify controlled fakes demonstrate the configured parallelism limit, queued jobs completing when a slot opens, progress when a notification is missed, and speech failure, timeout, rate-limit, and summary failure outcomes with the expected artifacts.

## 4. Meeting Results

- [x] 4.1 Implement owner-scoped list and transcript reads through the PostgreSQL repository, service, and HTTP handler. Verify unit tests cover the owner ID passed to the repository and pending and unavailable transcripts. Verify PostgreSQL tests cover empty and mixed-status lists, available summaries, full transcripts after a later stage fails, and identical missing and foreign ID errors.
- [x] 4.2 Implement literal, case-insensitive search with owner filtering and deterministic results. Verify unit tests cover input validation and forwarding the current user's ID and literal query. Verify PostgreSQL tests cover an empty result, a multiword match, mixed-case Cyrillic text, literal wildcard characters, duplicate matches in transcript and summary, matching snippets, and another user's matching material.
- [x] 4.3 Implement the owner-scoped chat context query, size-limited selection and provider call, and HTTP response. Verify service tests capture context from only the caller's three newest eligible meetings, including ties and multibyte text at the budget boundary. Verify empty context makes no LLM call and a failed, timed-out, or canceled call yields a safe user-facing error.

## 5. CLI and Server Lifecycle

- [x] 5.1 Wire `cmd/cli` to the HTTP commands in the design. Parse and validate the user ID, command, and arguments before sending requests. Stream the local file with a client-side size limit and preserve quoted phrases and questions. Verify CLI tests cover first-use identity forwarding, all six commands, output and exit status, unknown or incomplete commands, missing or unreadable files, and useful messages when the server or database is unavailable.
- [x] 5.2 Wire `cmd/server` to apply migrations, serve Gin, and start workers. Implement a shutdown signal path that closes admission and claims, drains HTTP and workers, cancels active providers after the drain deadline, finalizes jobs when PostgreSQL is available, and closes the pool after both handlers and workers exit. Verify a latch-based test proves a completed drain, cancellation during a provider call, preservation of unclaimed jobs, and rejection of new work during shutdown.
- [x] 5.3 Instrument service and server events with zap. Verify captured logs include registration, upload, job creation, status changes, provider calls and failures, database errors, and shutdown without raw credentials or meeting contents. Document the design's local trust model, mock fixtures, settings, and CLI examples in the README. Verify the examples run using the placeholder server config and `docker compose up -d db`.

## 6. End-to-End Verification

- [x] 6.1 Run the CLI against a server backed by the dedicated PostgreSQL test database in mock mode. Verify that `load` returns while a test provider is blocked, then exercise `list`, `status`, `get`, `find`, and `chat` after completion. Repeat reads and a question using a second ID, verify no crossover, and assert that a controlled provider error is visible through `status`.
- [x] 6.2 Run `go build ./...`, `go vet ./...`, and `go test -race -covermode=atomic -coverprofile=coverage.out ./...`. Run the PostgreSQL integration suite with `MEETCONSPECT_TEST_DB_DSN` set and verify those tests actually run. Review per-function coverage with `go tool cover -func=coverage.out` and keep test-only mocks outside the reported coverage.
