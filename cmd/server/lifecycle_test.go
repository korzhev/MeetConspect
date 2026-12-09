package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type idleWorkers struct {
	stopped chan struct{}
	done    chan struct{}
}

func (w idleWorkers) Start(ctx context.Context) {
	go func() {
		<-ctx.Done()
		close(w.done)
	}()
}

func (w idleWorkers) StopClaims()           { close(w.stopped) }
func (w idleWorkers) Done() <-chan struct{} { return w.done }

func waitSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for server lifecycle event")
	}
}

func TestAdmissionRejectsNewWorkAfterShutdownStarts(t *testing.T) {
	gate := admission{next: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a new request reached the handler after admission closed")
	}), timeout: time.Second}
	gate.stop()
	response := httptest.NewRecorder()
	gate.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/", nil))
	require.Equal(t, http.StatusServiceUnavailable, response.Code)
}

func TestShutdownCancelsAnActiveRequestAtDrainDeadline(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	requestEntered, requestExited := make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(requestEntered)
		<-r.Context().Done()
		close(requestExited)
	})
	workers := idleWorkers{stopped: make(chan struct{}), done: make(chan struct{})}
	errs := make(chan error, 1)
	go func() {
		errs <- serve(ctx, listener, handler, workers, serverTimeouts{request: time.Second, drain: 25 * time.Millisecond}, zap.NewNop())
	}()
	client := &http.Client{Timeout: time.Second}
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		response, err := client.Get("http://" + listener.Addr().String())
		if err == nil {
			_ = response.Body.Close()
		}
	}()
	waitSignal(t, requestEntered)
	cancel()
	waitSignal(t, workers.stopped)
	waitSignal(t, requestExited)
	waitSignal(t, workers.done)
	waitSignal(t, clientDone)
	select {
	case err := <-errs:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("server remained active after canceling the request")
	}
}

func TestShutdownLetsAdmittedRequestFinishDuringDrain(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
			_, _ = io.WriteString(w, "finished")
		case <-r.Context().Done():
			http.Error(w, "canceled", http.StatusRequestTimeout)
		}
	})
	workers := idleWorkers{stopped: make(chan struct{}), done: make(chan struct{})}
	errs := make(chan error, 1)
	go func() {
		errs <- serve(ctx, listener, handler, workers, serverTimeouts{request: 3 * time.Second, drain: time.Second}, zap.NewNop())
	}()
	client := &http.Client{Timeout: 3 * time.Second}
	body := make(chan string, 1)
	go func() {
		response, err := client.Get("http://" + listener.Addr().String())
		if err != nil {
			body <- err.Error()
			return
		}
		defer response.Body.Close()
		text, _ := io.ReadAll(response.Body)
		body <- string(text)
	}()
	waitSignal(t, entered)
	cancel()
	waitSignal(t, workers.stopped)
	close(release)
	select {
	case result := <-body:
		require.Equal(t, "finished", result)
	case <-time.After(5 * time.Second):
		t.Fatal("admitted handler did not return")
	}
	select {
	case err := <-errs:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("server did not finish draining")
	}
}
