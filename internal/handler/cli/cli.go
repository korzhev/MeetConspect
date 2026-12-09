package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/korzhev/meetconspect/internal/config"
	"github.com/korzhev/meetconspect/internal/model"
)

const usage = "meetconspect [--user-id ID] [--server-url URL] [--max-upload-bytes N] [--timeout DURATION] <load|list|status|get|find|chat> [argument]"

var errUploadTooLarge = errors.New("file exceeds the upload size limit")

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	settings, remaining, err := config.ParseCLI(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, usage)
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		fmt.Fprintln(stderr, usage)
		return 2
	}
	name, argument, err := parseCommand(remaining)
	if err != nil {
		fmt.Fprintln(stderr, err)
		fmt.Fprintln(stderr, usage)
		return 2
	}

	ctx, cancel := context.WithTimeout(ctx, settings.RequestTimeout)
	defer cancel()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if err := execute(ctx, client, settings, name, argument, stdout); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func parseCommand(args []string) (name, argument string, err error) {
	if len(args) == 0 {
		return "", "", errors.New("provide a command")
	}
	switch args[0] {
	case "list":
		if len(args) != 1 {
			return "", "", errors.New("list takes no arguments")
		}
		return args[0], "", nil
	case "load", "status", "get", "find", "chat":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return "", "", fmt.Errorf("%s requires one argument", args[0])
		}
		if (args[0] == "status" || args[0] == "get") && !config.ValidUserID(args[1]) {
			return "", "", errors.New("provide a valid meeting ID")
		}
		if args[0] == "find" && invalidText(args[1], model.MaxSearchCharacters) {
			return "", "", errors.New("provide a valid search phrase within the supported length")
		}
		if args[0] == "chat" && invalidText(args[1], model.MaxQuestionCharacters) {
			return "", "", errors.New("provide a valid question within the supported length")
		}
		return args[0], args[1], nil
	default:
		return "", "", fmt.Errorf("unknown command %q", args[0])
	}
}

func invalidText(value string, maxCharacters int) bool {
	value = strings.TrimSpace(value)
	return !utf8.ValidString(value) || strings.ContainsRune(value, 0) || utf8.RuneCountInString(value) > maxCharacters
}

func execute(ctx context.Context, client *http.Client, settings config.CLI, name, argument string, stdout io.Writer) error {
	method, route, field := http.MethodGet, "/v1/meetings", ""
	var body io.Reader
	var contentType string
	switch name {
	case "load":
		info, err := os.Stat(argument)
		if err != nil {
			return fmt.Errorf("open file: %w", err)
		}
		if err := checkUpload(info, settings.MaxUploadBytes); err != nil {
			return err
		}
		file, err := os.Open(argument)
		if err != nil {
			return fmt.Errorf("open file: %w", err)
		}
		defer file.Close()
		body, contentType, err = multipartFile(file, settings.MaxUploadBytes)
		if err != nil {
			return err
		}
		method, field = http.MethodPost, "id"
	case "status":
		route += "/" + url.PathEscape(argument) + "/status"
	case "get":
		route += "/" + url.PathEscape(argument) + "/transcript"
		field = "transcript"
	case "find":
		route = "/v1/search?" + url.Values{"q": {argument}}.Encode()
	case "chat":
		question, err := json.Marshal(map[string]string{"question": argument})
		if err != nil {
			return err
		}
		method, route, field = http.MethodPost, "/v1/chat", "answer"
		body, contentType = bytes.NewReader(question), "application/json"
	}

	request, err := http.NewRequestWithContext(ctx, method, settings.ServerURL+route, body)
	if err != nil {
		return errors.New("could not create a request for the MeetConspect server")
	}
	request.Header.Set("X-User-ID", settings.UserID)
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response, err := client.Do(request)
	if err != nil {
		if errors.Is(err, errUploadTooLarge) {
			return errUploadTooLarge
		}
		if ctx.Err() != nil {
			return fmt.Errorf("command did not finish: %w", ctx.Err())
		}
		return errors.New("could not reach the MeetConspect server")
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		var failure struct{ Message string }
		if err := json.NewDecoder(io.LimitReader(response.Body, 8192)).Decode(&failure); err == nil && failure.Message != "" {
			return errors.New(failure.Message)
		}
		return fmt.Errorf("MeetConspect server returned HTTP %d", response.StatusCode)
	}
	if field != "" {
		var result map[string]string
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil || result[field] == "" {
			return errors.New("MeetConspect server returned an invalid result")
		}
		text := result[field]
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		_, err := io.WriteString(stdout, text)
		return err
	}
	var result json.RawMessage
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return errors.New("MeetConspect server returned an invalid result")
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}

func multipartFile(file *os.File, sizeLimit int64) (io.Reader, string, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, "", fmt.Errorf("read file information: %w", err)
	}
	if err := checkUpload(info, sizeLimit); err != nil {
		return nil, "", err
	}
	var envelope bytes.Buffer
	writer := multipart.NewWriter(&envelope)
	if _, err := writer.CreateFormFile("file", filepath.Base(file.Name())); err != nil {
		return nil, "", err
	}
	prefixLength := envelope.Len()
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	prefix, suffix := envelope.Bytes()[:prefixLength], envelope.Bytes()[prefixLength:]
	body := io.MultiReader(bytes.NewReader(prefix), &uploadReader{source: file, remaining: sizeLimit}, bytes.NewReader(suffix))
	return body, writer.FormDataContentType(), nil
}

func checkUpload(info os.FileInfo, sizeLimit int64) error {
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("provide a nonempty regular file")
	}
	if info.Size() > sizeLimit {
		return errUploadTooLarge
	}
	return nil
}

type uploadReader struct {
	source    io.Reader
	remaining int64
}

func (r *uploadReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.remaining == 0 {
		var extra [1]byte
		n, err := r.source.Read(extra[:])
		if n != 0 {
			return 0, errUploadTooLarge
		}
		return 0, err
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.source.Read(p)
	r.remaining -= int64(n)
	return n, err
}
