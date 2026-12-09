# meeting-results Specification

## Purpose

Let users find and read their own saved meeting materials and ask questions grounded in those materials.

## Requirements

### Requirement: List the current user's meetings

The system SHALL return only meetings owned by the current user through `list`, including each meeting's ID, creation time, current status, and summary when available.

#### Scenario: List meetings across processing states
- **GIVEN** the current user has queued and completed meetings and another user has also submitted meetings
- **WHEN** the current user runs `list`
- **THEN** the result includes the current user's meetings with their statuses and available summaries
- **AND** meetings belonging to the other user are absent

### Requirement: Retrieve an owned meeting's transcript

The system SHALL return the full saved transcript through `get <id>` for a meeting owned by the current user and distinguish an owned meeting with a pending or unavailable transcript.

#### Scenario: Retrieve a saved transcript
- **WHEN** the owner requests a meeting for which transcription was saved
- **THEN** the system returns the full transcript, including when a later processing stage failed

#### Scenario: Request an owned meeting without a transcript
- **WHEN** the owner requests a meeting before any transcript has been saved
- **THEN** the system reports that the transcript is pending, or unavailable if processing failed

#### Scenario: Hide a meeting from another user
- **WHEN** the current user requests a missing meeting or another user's meeting by ID
- **THEN** both cases return the same meeting-not-found error

### Requirement: Search the current user's saved materials

The system SHALL search the current user's saved transcripts and summaries for a literal word or phrase, case-insensitively. Each result SHALL include the meeting ID, creation time, current status, and a matching text fragment.

#### Scenario: Search for a phrase
- **GIVEN** the same phrase is saved in meetings owned by different users
- **WHEN** the current user searches for that phrase
- **THEN** only matching meetings owned by the current user appear, once per meeting, with the required fields

#### Scenario: Return an empty search result
- **WHEN** the current user's materials contain no match
- **THEN** the system returns an empty result

### Requirement: Answer questions using the current user's materials

The system SHALL answer `chat <text>` through the configured LLM using a bounded selection of saved materials owned by the current user. It SHALL provide a clear error if the user has no usable material or the answer cannot be obtained.

#### Scenario: Ask about saved materials
- **WHEN** a user with saved transcripts asks a question
- **THEN** the LLM receives the question and context drawn only from that user's saved materials
- **AND** the user receives the answer

#### Scenario: Ask without saved material
- **WHEN** a user with no saved transcripts asks a question
- **THEN** the system reports that no meeting material is available and makes no LLM call

#### Scenario: Answer provider is unavailable
- **WHEN** an answer request to the LLM fails, times out, or is canceled
- **THEN** the system reports an understandable error without disclosing provider internals
