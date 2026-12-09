package handler

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/korzhev/meetconspect/internal/config"
	"github.com/korzhev/meetconspect/internal/service"
)

func (s *server) list(c *gin.Context) {
	result, err := s.commands.List(c.Request.Context(), c.GetString("userID"))
	if err != nil {
		mapError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (s *server) transcript(c *gin.Context) {
	id := c.Param("id")
	if !config.ValidUserID(id) {
		mapError(c, service.ErrNotFound)
		return
	}
	text, err := s.commands.Transcript(c.Request.Context(), c.GetString("userID"), id)
	if err != nil {
		mapError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"transcript": text})
}

func (s *server) search(c *gin.Context) {
	result, err := s.commands.Search(c.Request.Context(), c.GetString("userID"), c.Query("q"))
	if err != nil {
		mapError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (s *server) chat(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64*1024)
	defer c.Request.Body.Close()
	var input struct {
		Question string `json:"question"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		sendError(c, http.StatusBadRequest, "invalid_question", "provide one JSON object containing a question")
		return
	}
	answer, err := s.commands.Chat(c.Request.Context(), c.GetString("userID"), input.Question)
	if err != nil {
		mapError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"answer": answer})
}
