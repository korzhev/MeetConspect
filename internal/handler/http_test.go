package handler

import (
	"bytes"
	"context"
	"encoding/binary"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/korzhev/meetconspect/internal/model"
	"github.com/korzhev/meetconspect/internal/service"
	"github.com/stretchr/testify/require"
)

type commandStub struct {
	Commands
	submit func(context.Context, string, model.Upload) (string, error)
	status func(context.Context, string, string) (model.MeetingStatus, error)
}

func (s commandStub) Submit(ctx context.Context, owner string, upload model.Upload) (string, error) {
	return s.submit(ctx, owner, upload)
}

func (s commandStub) Status(ctx context.Context, owner, id string) (model.MeetingStatus, error) {
	return s.status(ctx, owner, id)
}

func requestUpload(t *testing.T, filename string, payload []byte) *http.Request {
	t.Helper()
	body := new(bytes.Buffer)
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = part.Write(payload)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	request := httptest.NewRequest(http.MethodPost, "/v1/meetings", body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("X-User-ID", "alice")
	return request
}

func TestUploadSendsRecognizedTextToTheCommand(t *testing.T) {
	router := New(commandStub{submit: func(_ context.Context, owner string, upload model.Upload) (string, error) {
		require.Equal(t, "alice", owner)
		require.Equal(t, model.TextPlain, upload.MediaType)
		require.Equal(t, "Meeting notes", string(upload.Content))
		return "meeting-id", nil
	}}, 32, 1, true)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, requestUpload(t, "fixture.txt", []byte("Meeting notes")))
	require.Equal(t, http.StatusAccepted, response.Code)
	require.JSONEq(t, `{"id":"meeting-id"}`, response.Body.String())
}

func TestUploadRecognizesWAV(t *testing.T) {
	// An odd-sized metadata chunk has one padding byte before the audio data.
	payload := waveWithChunks(testWaveFormat + "JUNK\x01\x00\x00\x00x\x00" + "data\x02\x00\x00\x00\x80\x81")
	router := New(commandStub{submit: func(_ context.Context, _ string, upload model.Upload) (string, error) {
		require.Equal(t, model.AudioWAV, upload.MediaType)
		require.Equal(t, payload, upload.Content)
		return "audio-id", nil
	}}, 1024, 1, false)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, requestUpload(t, "recording.wav", payload))
	require.Equal(t, http.StatusAccepted, response.Code)
}

// PCM, one channel, 8000 Hz, one byte per sample.
const testWaveFormat = "fmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00"

func waveWithChunks(chunks string) []byte {
	wave := []byte("RIFF\x00\x00\x00\x00WAVE" + chunks)
	binary.LittleEndian.PutUint32(wave[4:8], uint32(len(wave)-8))
	return wave
}

func requireRejectedWAV(t *testing.T, payload []byte) {
	t.Helper()
	submitted := false
	router := New(commandStub{submit: func(context.Context, string, model.Upload) (string, error) {
		submitted = true
		return "audio-id", nil
	}}, 1024, 1, true)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, requestUpload(t, "broken.wav", payload))
	require.Equal(t, http.StatusUnsupportedMediaType, response.Code)
	require.Contains(t, response.Body.String(), `"unsupported_file"`)
	require.False(t, submitted)
}

func TestUploadRejectsTruncatedWAVHeader(t *testing.T) {
	requireRejectedWAV(t, []byte("RIFF\x06\x00\x00\x00WAVEfmt "))
}

func TestUploadRejectsTruncatedWAVSamples(t *testing.T) {
	// The RIFF size matches the file, but the data chunk promises more samples.
	requireRejectedWAV(t, waveWithChunks(testWaveFormat+"data\x04\x00\x00\x00\x80\x81"))
}

func TestUploadRejectsTruncatedWAVContainer(t *testing.T) {
	payload := waveWithChunks(testWaveFormat + "data\x02\x00\x00\x00\x80\x81")
	binary.LittleEndian.PutUint32(payload[4:8], uint32(len(payload)-8+2))
	requireRejectedWAV(t, payload)
}

func TestUploadRejectsWAVWithoutSamples(t *testing.T) {
	requireRejectedWAV(t, waveWithChunks(testWaveFormat+"data\x00\x00\x00\x00"))
}

func TestUploadRecognizesWAVWithoutFinalPad(t *testing.T) {
	payload := waveWithChunks(testWaveFormat + "data\x01\x00\x00\x00\x80")
	require.Equal(t, model.AudioWAV, uploadMediaType("recording.wav", payload, false))
}

func TestUploadRecognizesWAVSampleList(t *testing.T) {
	const fact = "fact\x04\x00\x00\x00\x03\x00\x00\x00"
	const sampleList = "LIST\x1a\x00\x00\x00wavl" + "data\x02\x00\x00\x00\x80\x81" + "slnt\x04\x00\x00\x00\x01\x00\x00\x00"
	payload := waveWithChunks(testWaveFormat + fact + sampleList)
	require.Equal(t, model.AudioWAV, uploadMediaType("recording.wav", payload, false))
}

func TestUploadRecognizesMP3(t *testing.T) {
	router := New(commandStub{submit: func(_ context.Context, _ string, upload model.Upload) (string, error) {
		require.Equal(t, model.AudioMP3, upload.MediaType)
		return "audio-id", nil
	}}, 1024, 1, false)
	response := httptest.NewRecorder()
	// MPEG-1 Layer III, 128 kbps, 44.1 kHz, one 417-byte frame.
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0x00})
	router.ServeHTTP(response, requestUpload(t, "recording.mp3", frame))
	require.Equal(t, http.StatusAccepted, response.Code)
}

func TestUploadRejectsTruncatedID3Tag(t *testing.T) {
	response := httptest.NewRecorder()
	New(commandStub{}, 1024, 1, false).ServeHTTP(response,
		requestUpload(t, "truncated.mp3", []byte("ID3\x03\x00\x00\x00\x00\x00\x01")))
	require.Equal(t, http.StatusUnsupportedMediaType, response.Code)
}

func TestUploadRejectsMPEGLayerII(t *testing.T) {
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfd, 0x90, 0x00})
	response := httptest.NewRecorder()
	New(commandStub{}, 1024, 1, false).ServeHTTP(response, requestUpload(t, "recording.mp2", frame))
	require.Equal(t, http.StatusUnsupportedMediaType, response.Code)
}

func TestUploadSlotReleasedAfterOversizedFile(t *testing.T) {
	router := New(commandStub{submit: func(context.Context, string, model.Upload) (string, error) {
		return "meeting-id", nil
	}}, 8, 1, true)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, requestUpload(t, "fixture.txt", []byte("123456789")))
	require.Equal(t, http.StatusRequestEntityTooLarge, response.Code)
	response = httptest.NewRecorder()
	router.ServeHTTP(response, requestUpload(t, "fixture.txt", []byte("fixture")))
	require.Equal(t, http.StatusAccepted, response.Code)
}

func TestUploadRejectsEmptyFile(t *testing.T) {
	response := httptest.NewRecorder()
	New(commandStub{}, 32, 1, true).ServeHTTP(response, requestUpload(t, "empty.txt", nil))
	require.Equal(t, http.StatusBadRequest, response.Code)
}

func TestUploadRejectsUnsupportedFile(t *testing.T) {
	response := httptest.NewRecorder()
	New(commandStub{}, 32, 1, false).ServeHTTP(response, requestUpload(t, "fixture.txt", []byte("not audio")))
	require.Equal(t, http.StatusUnsupportedMediaType, response.Code)
}

func TestUploadCanceledBeforeSubmission(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	response := httptest.NewRecorder()
	New(commandStub{}, 32, 1, true).ServeHTTP(response, requestUpload(t, "fixture.txt", []byte("fixture")).WithContext(ctx))
	require.Equal(t, http.StatusRequestTimeout, response.Code)
}

func TestStatusFormatsFailureAndTimestampsForOwner(t *testing.T) {
	created := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	router := New(commandStub{status: func(_ context.Context, owner, meetingID string) (model.MeetingStatus, error) {
		if owner != "alice" || meetingID != "known" {
			return model.MeetingStatus{}, service.ErrNotFound
		}
		return model.MeetingStatus{ID: meetingID, Status: model.Failed, CreatedAt: created,
			ChangedAt: created.Add(time.Second), FailureReason: "speech: provider unavailable"}, nil
	}}, 32, 1, true)
	status := func(owner, id string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/v1/meetings/"+id+"/status", nil)
		req.Header.Set("X-User-ID", owner)
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		return result
	}
	response := status("alice", "known")
	require.Equal(t, http.StatusOK, response.Code)
	require.JSONEq(t, `{"id":"known","status":"failed","created_at":"2026-11-01T12:00:00Z","changed_at":"2026-11-01T12:00:01Z","failure_reason":"speech: provider unavailable"}`, response.Body.String())
	missing, foreign := status("alice", "unknown"), status("bob", "known")
	require.Equal(t, http.StatusNotFound, missing.Code)
	require.Equal(t, missing.Code, foreign.Code)
	require.Equal(t, missing.Body.String(), foreign.Body.String())
}
