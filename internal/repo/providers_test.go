package repo

import (
	"context"
	"testing"

	"github.com/korzhev/meetconspect/internal/model"
	"github.com/stretchr/testify/require"
)

func TestMockSpeechReturnsPreparedFixture(t *testing.T) {
	text, err := (MockSpeech{}).Transcribe(t.Context(), model.Upload{
		MediaType: model.TextPlain, Content: []byte("  Share the notes tomorrow.\n"),
	})
	require.NoError(t, err)
	require.Equal(t, "Share the notes tomorrow.", text)
}

func TestMockSpeechReturnsDeterministicAudioTranscript(t *testing.T) {
	speech := MockSpeech{}
	upload := model.Upload{MediaType: model.AudioWAV, Content: []byte("WAVE")}
	first, err := speech.Transcribe(t.Context(), upload)
	require.NoError(t, err)
	second, err := speech.Transcribe(t.Context(), upload)
	require.NoError(t, err)
	require.NotEmpty(t, first)
	require.Equal(t, first, second)
}

func TestMockLLMUsesPreparedMaterials(t *testing.T) {
	llm := MockLLM{}
	summary, err := llm.Summarize(t.Context(), "Share the notes tomorrow.")
	require.NoError(t, err)
	require.Equal(t, "Summary: Share the notes tomorrow.", summary)
	answer, err := llm.Answer(t.Context(), "What was agreed?", []model.ChatMaterial{{Transcript: "Share the notes tomorrow."}})
	require.NoError(t, err)
	require.Equal(t, "From the meeting notes: Share the notes tomorrow.", answer)
}

func TestMockProvidersRespectCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := (MockSpeech{}).Transcribe(ctx, model.Upload{MediaType: model.AudioWAV})
	require.ErrorIs(t, err, context.Canceled)
	_, err = (MockLLM{}).Summarize(ctx, "transcript")
	require.ErrorIs(t, err, context.Canceled)
	_, err = (MockLLM{}).Answer(ctx, "question", nil)
	require.ErrorIs(t, err, context.Canceled)
}
