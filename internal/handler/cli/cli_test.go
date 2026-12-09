package cli

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func runCommand(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestLoadStreamsFileAndReturnsMeetingID(t *testing.T) {
	input := filepath.Join(t.TempDir(), "meeting notes.txt")
	require.NoError(t, os.WriteFile(input, []byte("Review action items."), 0600))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/meetings" || r.Header.Get("X-User-ID") != "alice" {
			http.Error(w, "wrong upload request", http.StatusBadRequest)
			return
		}
		reader, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		part, err := reader.NextPart()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		content, err := io.ReadAll(part)
		if err != nil || string(content) != "Review action items." || part.FileName() != "meeting notes.txt" {
			http.Error(w, "wrong file", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"meeting-id"}`)
	}))
	defer server.Close()
	code, output, errors := runCommand(t, "--server-url", server.URL, "--user-id", "alice", "load", input)
	require.Zero(t, code, errors)
	require.Equal(t, "meeting-id\n", output)
	require.Empty(t, errors)
}

func TestListForwardsConfiguredIdentity(t *testing.T) {
	t.Setenv("MEETCONSPECT_USER_ID", "configured")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/meetings" || r.Header.Get("X-User-ID") != "configured" {
			http.Error(w, "wrong list request", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `[]`)
	}))
	defer server.Close()
	code, output, errors := runCommand(t, "--server-url", server.URL, "list")
	require.Zero(t, code, errors)
	require.JSONEq(t, "[]", output)
}

func TestFindPreservesQuotedPhrase(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/search" || r.URL.Query().Get("q") != "what is 50% & more" {
			http.Error(w, "wrong search request", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `[{"id":"found"}]`)
	}))
	defer server.Close()
	code, output, errors := runCommand(t, "--server-url", server.URL, "--user-id", "alice", "find", "what is 50% & more")
	require.Zero(t, code, errors)
	require.JSONEq(t, `[{"id":"found"}]`, output)
}

func TestInvalidCommandIsReportedBeforeNetworkWork(t *testing.T) {
	code, output, errors := runCommand(t, "--user-id", "alice", "unexpected")
	require.Equal(t, 2, code)
	require.Empty(t, output)
	require.Contains(t, errors, "unknown command")
}

func TestMissingCommandArgumentIsActionable(t *testing.T) {
	code, _, errors := runCommand(t, "--user-id", "alice", "status")
	require.Equal(t, 2, code)
	require.Contains(t, errors, "requires")
}

func TestLoadReportsMissingLocalFile(t *testing.T) {
	code, output, errors := runCommand(t, "--user-id", "alice", "load", filepath.Join(t.TempDir(), "missing.wav"))
	require.Equal(t, 1, code)
	require.Empty(t, output)
	require.Contains(t, errors, "open file")
}

func TestGrowingUploadFailsBeforeMultipartCompletes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture.txt")
	require.NoError(t, os.WriteFile(path, []byte("abc"), 0600))
	file, err := os.Open(path)
	require.NoError(t, err)
	defer file.Close()
	body, _, err := multipartFile(file, 3)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte("abcd"), 0600))
	_, err = io.ReadAll(body)
	require.ErrorContains(t, err, "file exceeds the upload size limit")
}

func TestOversizedSearchIsRejectedBeforeCreatingRequest(t *testing.T) {
	code, _, errors := runCommand(t, "--user-id", "alice", "find", strings.Repeat("я", 257))
	require.Equal(t, 2, code)
	require.Contains(t, errors, "search phrase")
}

func TestCLIShowsSafeDatabaseFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"message":"database temporarily unavailable"}`)
	}))
	defer server.Close()
	code, output, errors := runCommand(t, "--server-url", server.URL, "--user-id", "alice", "list")
	require.Equal(t, 1, code)
	require.Empty(t, output)
	require.Contains(t, errors, "database temporarily unavailable")
}

func TestCLIReportsUnavailableServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.Close()
	code, _, errors := runCommand(t, "--server-url", server.URL, "--user-id", "alice", "list")
	require.Equal(t, 1, code)
	require.Contains(t, errors, "could not reach the MeetConspect server")
}
