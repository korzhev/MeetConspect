package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"go.uber.org/zap"
)

type workerLifecycle interface {
	Start(context.Context)
	StopClaims()
	Done() <-chan struct{}
}

type serverTimeouts struct {
	request time.Duration
	drain   time.Duration
}

type admission struct {
	next    http.Handler
	timeout time.Duration
	mu      sync.Mutex
	closed  bool
	active  sync.WaitGroup
}

func (a *admission) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"code":"shutting_down","message":"the server is shutting down"}`))
		return
	}
	a.active.Add(1)
	a.mu.Unlock()
	defer a.active.Done()
	ctx, cancel := context.WithTimeout(r.Context(), a.timeout)
	defer cancel()
	a.next.ServeHTTP(w, r.WithContext(ctx))
}

func (a *admission) stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
}

func serve(ctx context.Context, listener net.Listener, routes http.Handler, workers workerLifecycle, timeouts serverTimeouts, log *zap.Logger) error {
	workerCtx, cancelWorkers := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelWorkers()
	requestCtx, cancelRequests := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelRequests()
	gate := &admission{next: routes, timeout: timeouts.request}
	server := &http.Server{
		Handler: gate,
		BaseContext: func(net.Listener) context.Context {
			return requestCtx
		},
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       timeouts.request,
		WriteTimeout:      timeouts.request + 5*time.Second,
		IdleTimeout:       30 * time.Second,
		ErrorLog:          zap.NewStdLog(log),
	}
	workers.Start(workerCtx)
	result := make(chan error, 1)
	go func() { result <- server.Serve(listener) }()
	log.Info("server listening", zap.String("address", listener.Addr().String()))

	var serveErr error
	var listenerStopped bool
	select {
	case <-ctx.Done():
	case serveErr = <-result:
		listenerStopped = true
	}
	gate.stop()
	workers.StopClaims()
	log.Info("server shutdown started")
	drainCtx, finishDrain := context.WithTimeout(context.Background(), timeouts.drain)
	defer finishDrain()
	shutdownErr := server.Shutdown(drainCtx)
	if shutdownErr == nil {
		select {
		case <-workers.Done():
		case <-drainCtx.Done():
		}
	}
	cancelRequests()
	cancelWorkers()
	if shutdownErr != nil || drainCtx.Err() != nil {
		// Closing active connections unblocks any ongoing HTTP body reads.
		_ = server.Close()
	}
	gate.active.Wait()
	<-workers.Done()
	if !listenerStopped {
		serveErr = <-result
	}
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		return serveErr
	}
	log.Info("server requests and workers stopped")
	return nil
}
