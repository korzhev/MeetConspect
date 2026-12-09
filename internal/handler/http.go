package handler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/korzhev/meetconspect/internal/config"
	"github.com/korzhev/meetconspect/internal/model"
	"github.com/korzhev/meetconspect/internal/service"
)

type Commands interface {
	Submit(ctx context.Context, userID string, upload model.Upload) (string, error)
	Status(ctx context.Context, userID, meetingID string) (model.MeetingStatus, error)
	List(ctx context.Context, userID string) ([]model.Meeting, error)
	Transcript(ctx context.Context, userID, meetingID string) (string, error)
	Search(ctx context.Context, userID, query string) ([]model.SearchResult, error)
	Chat(ctx context.Context, userID, question string) (string, error)
}

type server struct {
	commands  Commands
	maxUpload int64
	slots     chan struct{}
	allowText bool
}

func New(commands Commands, maxUpload int64, concurrentUploads int, allowText bool) http.Handler {
	h := &server{commands: commands, maxUpload: maxUpload, slots: make(chan struct{}, concurrentUploads), allowText: allowText}
	router := gin.New()
	api := router.Group("/v1", func(c *gin.Context) {
		ids := c.Request.Header.Values("X-User-ID")
		if len(ids) != 1 || !config.ValidUserID(ids[0]) {
			sendError(c, http.StatusBadRequest, "invalid_user", "provide a valid user ID")
			return
		}
		c.Set("userID", ids[0])
	})
	api.POST("/meetings", h.upload)
	api.GET("/meetings", h.list)
	api.GET("/meetings/:id/status", h.status)
	api.GET("/meetings/:id/transcript", h.transcript)
	api.GET("/search", h.search)
	api.POST("/chat", h.chat)
	return router
}

func (s *server) status(c *gin.Context) {
	id := c.Param("id")
	if !config.ValidUserID(id) {
		mapError(c, service.ErrNotFound)
		return
	}
	result, err := s.commands.Status(c.Request.Context(), c.GetString("userID"), id)
	if err != nil {
		mapError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (s *server) upload(c *gin.Context) {
	if err := c.Request.Context().Err(); err != nil {
		mapError(c, err)
		return
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		sendError(c, http.StatusServiceUnavailable, "upload_busy", "upload capacity is busy, try again shortly")
		return
	}

	const multipartOverhead = 64 * 1024
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, s.maxUpload+multipartOverhead)
	defer c.Request.Body.Close()
	reader, err := c.Request.MultipartReader()
	if err != nil {
		sendError(c, http.StatusBadRequest, "invalid_upload", "provide exactly one multipart file field named file")
		return
	}
	part, err := reader.NextPart()
	if err != nil {
		uploadReadError(c, err)
		return
	}
	if part.FormName() != "file" || part.FileName() == "" {
		sendError(c, http.StatusBadRequest, "invalid_upload", "provide exactly one multipart file field named file")
		return
	}
	data, err := io.ReadAll(io.LimitReader(part, s.maxUpload+1))
	if err != nil {
		uploadReadError(c, err)
		return
	}
	if int64(len(data)) > s.maxUpload {
		sendError(c, http.StatusRequestEntityTooLarge, "upload_too_large", "file exceeds the upload size limit")
		return
	}
	if len(data) == 0 {
		sendError(c, http.StatusBadRequest, "empty_file", "file is empty")
		return
	}
	if _, err := reader.NextPart(); err != io.EOF {
		uploadReadError(c, err)
		return
	}
	mediaType := uploadMediaType(part.FileName(), data, s.allowText)
	if mediaType == "" {
		sendError(c, http.StatusUnsupportedMediaType, "unsupported_file", "file format is unsupported")
		return
	}
	ctx := c.Request.Context()
	if err := ctx.Err(); err != nil {
		mapError(c, err)
		return
	}
	id, err := s.commands.Submit(ctx, c.GetString("userID"), model.Upload{MediaType: mediaType, Content: data})
	if err != nil {
		mapError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"id": id})
}

func uploadMediaType(filename string, data []byte, allowText bool) string {
	switch http.DetectContentType(data) {
	case "audio/wave", "audio/wav":
		if completeWAV(data) {
			return model.AudioWAV
		}
		return ""
	}
	if hasMP3Frame(data) {
		return model.AudioMP3
	}
	if allowText && strings.EqualFold(filepath.Ext(filename), ".txt") && utf8.Valid(data) &&
		!strings.ContainsRune(string(data), 0) && strings.TrimSpace(string(data)) != "" {
		return model.TextPlain
	}
	return ""
}

func hasMP3Frame(data []byte) bool {
	if bytes.HasPrefix(data, []byte("ID3")) {
		if len(data) < 10 || data[3] < 2 || data[3] > 4 || data[4] == 0xff {
			return false
		}
		end := 0
		for _, b := range data[6:10] {
			if b >= 128 {
				return false
			}
			end = end<<7 | int(b)
		}
		end += 10
		if data[3] == 4 && data[5]&0x10 != 0 {
			end += 10
		}
		if end > len(data) {
			return false
		}
		data = data[end:]
	}
	if len(data) < 4 || data[0] != 0xff || data[1]&0xe6 != 0xe2 {
		return false
	}
	version := (data[1] >> 3) & 3
	bitrateIndex := (data[2] >> 4) & 15
	rateIndex := (data[2] >> 2) & 3
	if version == 1 || bitrateIndex == 15 || rateIndex == 3 {
		return false
	}
	if bitrateIndex == 0 {
		// Free-format streams determine frame length from the next matching header.
		for i := 5; i+4 <= len(data); i++ {
			if data[i] == data[0] && data[i+1]&0xfe == data[1]&0xfe && data[i+2]&0xfc == data[2]&0xfc {
				return true
			}
		}
		return false
	}
	rates := [...]int{44100, 48000, 32000}
	sampleRate := rates[rateIndex]
	bitrates := [...]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}
	coefficient := 144
	if version != 3 {
		bitrates = [...]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}
		coefficient = 72
		sampleRate /= 2
		if version == 0 {
			sampleRate /= 2
		}
	}
	frameLength := coefficient*bitrates[bitrateIndex]*1000/sampleRate + int((data[2]>>1)&1)
	return len(data) >= frameLength
}

func uploadReadError(c *gin.Context, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		sendError(c, http.StatusRequestEntityTooLarge, "upload_too_large", "file exceeds the upload size limit")
		return
	}
	if err := c.Request.Context().Err(); err != nil {
		mapError(c, err)
		return
	}
	sendError(c, http.StatusBadRequest, "invalid_upload", "provide exactly one complete multipart file")
}

func sendError(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{"code": code, "message": message})
}

func mapError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrNotFound):
		sendError(c, http.StatusNotFound, "meeting_not_found", "meeting not found")
	case errors.Is(err, service.ErrDatabase):
		sendError(c, http.StatusServiceUnavailable, "database_unavailable", "database temporarily unavailable")
	case errors.Is(err, service.ErrTranscriptPending):
		sendError(c, http.StatusConflict, "transcript_pending", "transcript is pending")
	case errors.Is(err, service.ErrTranscriptUnavailable):
		sendError(c, http.StatusConflict, "transcript_unavailable", "transcript is unavailable")
	case errors.Is(err, service.ErrNoMaterial):
		sendError(c, http.StatusConflict, "no_material", "no saved meeting material is available")
	case errors.Is(err, service.ErrInvalidInput):
		sendError(c, http.StatusBadRequest, "invalid_input", "provide a valid search phrase or question within the supported length")
	case errors.Is(err, service.ErrProviderTimeout):
		sendError(c, http.StatusGatewayTimeout, "provider_timeout", "answer provider timed out")
	case errors.Is(err, service.ErrProviderRateLimited):
		sendError(c, http.StatusTooManyRequests, "provider_rate_limited", "answer provider is rate limited")
	case errors.Is(err, service.ErrProviderUnavailable):
		sendError(c, http.StatusBadGateway, "provider_unavailable", "answer provider is unavailable")
	case errors.Is(err, context.Canceled):
		sendError(c, http.StatusRequestTimeout, "request_canceled", "request was canceled")
	case errors.Is(err, context.DeadlineExceeded):
		sendError(c, http.StatusRequestTimeout, "request_timeout", "request timed out")
	default:
		sendError(c, http.StatusInternalServerError, "internal_error", "the command could not be completed")
	}
}
