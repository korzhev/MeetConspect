# meeting-submission Specification

## Purpose

Give users a command-line entry point for registering and submitting a local recording for background processing.

## Requirements

### Requirement: CLI commands accept a user ID

The CLI SHALL accept a user ID from an argument or configuration and support `load <path>`, `list`, `status <id>`, `get <id>`, `find <keyword>`, and `chat <text>`. A search phrase or question can be supplied as a quoted argument.

#### Scenario: Resolve the user for a command
- **WHEN** a user supplies a valid ID and invokes a supported command with its required arguments
- **THEN** the CLI performs the command for that ID

#### Scenario: Reject incorrect command usage
- **WHEN** a command is unknown or a required argument or user ID is missing or invalid
- **THEN** the CLI reports the problem and exits unsuccessfully without submitting a request

### Requirement: Register users automatically

The system SHALL create and retain a user record on the first valid request using that user ID. Concurrent first requests SHALL resolve to the same stored user.

#### Scenario: List on first use
- **WHEN** a new user ID is used to list meetings
- **THEN** the system registers the user and returns an empty list

#### Scenario: Handle concurrent first requests
- **WHEN** two valid requests arrive for the same previously unseen user ID
- **THEN** both use the same user record

### Requirement: Accept a file and return its meeting ID

The system SHALL accept supported local audio files and test fixtures in test mode. A successful submission SHALL durably store the file, its owning meeting, and its initial processing job together and return the meeting ID without waiting for transcription or summarization.

#### Scenario: Accept a recording while the provider is busy
- **WHEN** the user runs `load <path>` for a valid file and speech processing is blocked
- **THEN** the command still returns a meeting ID and its owner can check the job with `status <id>`

#### Scenario: Reject an invalid file
- **WHEN** the local file is missing, unreadable, empty, unsupported, or exceeds the configured upload limit
- **THEN** the user receives an actionable error and no meeting or job is created

#### Scenario: Abort an incomplete submission
- **WHEN** a database write fails before the upload transaction commits
- **THEN** no partial meeting, job, or file remains and the command reports that submission failed
