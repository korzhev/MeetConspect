# meeting-processing Specification

## Purpose

Process accepted meeting files in the background and expose enough status to diagnose and explain the outcome.

## Requirements

### Requirement: Process accepted meetings in the background

The system SHALL limit concurrent processing to a configured maximum and continue accepting commands while speech recognition and summarization run. Workers SHALL use replaceable speech and LLM clients for transcription and summarization.

#### Scenario: Enforce the worker limit
- **GIVEN** all processing slots are occupied
- **WHEN** more valid files are submitted
- **THEN** the system accepts them as queued jobs and active processing stays within the configured limit

#### Scenario: Complete a meeting in order
- **WHEN** a worker successfully processes a queued file
- **THEN** the job moves through `created`, `processing`, `transcribed`, `summarized`, and `completed` in that order
- **AND** the transcript and summary are durable by the time their corresponding statuses are stored

### Requirement: Report an owned meeting's status

The system SHALL expose the meeting ID, creation time, current status, and time of the latest status transition through `status <id>`. For a failed job, it SHALL include a user-readable failure message.

#### Scenario: Read job status
- **WHEN** the owner checks a meeting's status
- **THEN** the response shows the meeting ID, current status and timestamps, and the recorded failure message if applicable

#### Scenario: Hide meetings outside the current user's scope
- **WHEN** a user checks an unknown meeting ID or an ID belonging to another user
- **THEN** both cases return the same meeting-not-found error

### Requirement: Persist failed processing outcomes

The system SHALL bound external operations with timeouts and cancellation. A provider failure SHALL store a safe reason and mark the job `failed` together, preserving artifacts already committed by successful stages.

#### Scenario: Speech provider fails
- **WHEN** speech recognition fails, times out, or is rate limited by a configured provider
- **THEN** status reports a speech-stage failure and the job produces no transcript

#### Scenario: Summarization fails after transcription
- **WHEN** the LLM fails after transcription succeeds
- **THEN** status reports a summarization failure and the saved transcript remains available to its owner

### Requirement: Run providers locally in test mode

The system SHALL allow provider selection through configuration and support a test mode that returns prepared transcription, summary, and question-answer results without external API calls.

#### Scenario: Process a meeting and ask about it without network providers
- **WHEN** a user submits a supported test fixture with both mock clients configured and asks about the processed material
- **THEN** the transcript, summary, and answer use deterministic fixture data without contacting external APIs

### Requirement: Stop background processing cleanly

The application SHALL stop accepting new work during graceful shutdown, give active jobs a bounded drain period, cancel jobs that exceed it, and release its workers and database connections.

#### Scenario: Cancel an active job after the drain period
- **GIVEN** the database is available and a provider call is still running when the drain period expires
- **WHEN** the application shuts down
- **THEN** it cancels that call, records a shutdown failure for the job, and releases its worker and database connections
- **AND** jobs that were already queued and remain unclaimed are still queued when the application stops

### Requirement: Log diagnostic events safely

The application SHALL emit structured events for user registration, uploads, job creation, status changes, provider calls and failures, database errors, and shutdown. It SHALL omit credentials and other sensitive content from logs.

#### Scenario: Diagnose a provider or database failure
- **WHEN** a provider or database operation fails
- **THEN** the logs identify the affected operation and include a meeting or job ID when available without exposing raw provider or database secrets, recording contents, or meeting text
