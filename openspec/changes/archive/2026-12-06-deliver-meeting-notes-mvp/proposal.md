# Proposal

## Why

Meeting recordings are hard to find and act on when transcripts, notes, and decisions live in different places. MeetConspect currently has starter entry points. This change delivers the complete required workflow in the README so users can submit a recording and retrieve its results through the CLI.

## What Changes

- Provide CLI commands for uploading a local file, listing meetings, checking status, retrieving transcripts, searching meeting content, and asking questions. Automatically register a user on first use of their user ID.
- Process accepted uploads in the background with bounded concurrency, visible status transitions, and stored errors. Save the transcript and summary and scope all meeting data and question context to the current user.
- Add PostgreSQL migrations, transaction boundaries, and indexes for the main query paths. Provide configurable speech and LLM interfaces with deterministic local implementations for demos and tests.
- Add structured logging, operation timeouts and cancellation, graceful shutdown, and unit, PostgreSQL integration, and concurrency checks.
- Optional features such as retry and delete commands, full-text ranking, real provider integrations, a web or messaging UI, and recovery of in-flight jobs after an abrupt process exit are outside this change.

## Capabilities

### New Capabilities

- `meeting-submission` covers the CLI command boundary, automatic registration, and durable acceptance of a meeting file.
- `meeting-processing` covers the asynchronous job lifecycle, provider contracts, status reporting, and safe operation of background workers.
- `meeting-results` covers user-scoped listing, transcript retrieval, keyword search, and questions grounded in saved meeting materials.

### Modified Capabilities

## Impact

The change uses the existing Go CLI and server entry points, layered packages under `internal/`, embedded SQL migrations, and PostgreSQL. It introduces a local HTTP API for the CLI, configurable mock clients, and tests alongside the packages they exercise.
