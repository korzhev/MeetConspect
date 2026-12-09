package model

import "time"

type Status string

const (
	Created     Status = "created"
	Processing  Status = "processing"
	Transcribed Status = "transcribed"
	Summarized  Status = "summarized"
	Completed   Status = "completed"
	Failed      Status = "failed"
)

const (
	AudioWAV  = "audio/wav"
	AudioMP3  = "audio/mpeg"
	TextPlain = "text/plain"

	MaxSearchCharacters   = 256
	MaxQuestionCharacters = 4096
)

type Upload struct {
	MediaType string
	Content   []byte
}

type Job struct {
	MeetingID string
	ClaimID   string
	Upload    Upload
}

type Meeting struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Status    Status    `json:"status"`
	Summary   *string   `json:"summary,omitempty"`
}

type MeetingStatus struct {
	ID            string    `json:"id"`
	CreatedAt     time.Time `json:"created_at"`
	Status        Status    `json:"status"`
	ChangedAt     time.Time `json:"changed_at"`
	FailureReason string    `json:"failure_reason,omitempty"`
}

type Transcript struct {
	Status Status
	Text   *string
}

type SearchResult struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Status    Status    `json:"status"`
	Fragment  string    `json:"fragment"`
}

type ChatMaterial struct {
	Transcript string
	Summary    string
}
