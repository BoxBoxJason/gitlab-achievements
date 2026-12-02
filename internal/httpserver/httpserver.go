// Package httpserver serves the app's HTTP routes: health and readiness
// probes, the webhook endpoint and mounted handlers.
package httpserver

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"

	"github.com/boxboxjason/gitlab-achievements/internal/metrics"
)

// WebhookPath is the path GitLab webhooks deliver events to.
const WebhookPath = "/webhooks/gitlab"

// Checker reports whether a dependency is currently reachable.
type Checker func(ctx context.Context) error

// ErrorLogger receives the error behind a failed readiness check. The
// /readyz response only carries a short reason.
type ErrorLogger func(reason string, err error)

// Server serves the app's HTTP routes. /readyz reports not ready until
// SetReady(true) is called.
type Server struct {
	mux         *http.ServeMux
	dbCheck     Checker
	gitlabCheck Checker
	logError    ErrorLogger
	ready       atomic.Bool
}

// New builds a Server. dbCheck and gitlabCheck are run on every /readyz
// request. logError may be nil.
func New(dbCheck, gitlabCheck Checker, logError ErrorLogger) *Server {
	srv := &Server{
		mux:         http.NewServeMux(),
		dbCheck:     dbCheck,
		gitlabCheck: gitlabCheck,
		logError:    logError,
	}

	srv.mux.HandleFunc("GET /healthz", srv.handleHealthz)
	srv.mux.HandleFunc("GET /readyz", srv.handleReadyz)

	metrics.TrackReadiness(srv.ready.Load)

	return srv
}

// SetReady sets whether bootstrap has completed, as reported by /readyz and
// the ready metric. It is safe for concurrent use.
func (s *Server) SetReady(ready bool) {
	s.ready.Store(ready)
}

// MountWebhook routes POST requests to WebhookPath to handler and answers
// other methods with 405. It must be called before Handler, and at most
// once.
func (s *Server) MountWebhook(handler http.Handler) {
	s.mux.Handle("POST "+WebhookPath, handler)
	s.mux.HandleFunc(WebhookPath, func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Allow", http.MethodPost)
		http.Error(resp, "method not allowed", http.StatusMethodNotAllowed)
	})
}

// Mount attaches handler at a net/http ServeMux pattern. It must be called
// before Handler, and at most once per pattern.
func (s *Server) Mount(pattern string, handler http.Handler) {
	s.mux.Handle(pattern, handler)
}

// Handler returns the server's routes, ready to be passed to http.Server.
func (s *Server) Handler() http.Handler {
	return s.mux
}

// handleHealthz always answers 200.
func (*Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// handleReadyz answers 200 when bootstrap has completed and the database
// and GitLab are reachable, 503 otherwise.
func (s *Server) handleReadyz(resp http.ResponseWriter, req *http.Request) {
	if !s.ready.Load() {
		s.writeUnready(resp, "bootstrap not complete")

		return
	}

	ctx := req.Context()

	dbErr := s.dbCheck(ctx)
	if dbErr != nil {
		s.logCheckFailure("database unreachable", dbErr)
		s.writeUnready(resp, "database unreachable")

		return
	}

	gitlabErr := s.gitlabCheck(ctx)
	if gitlabErr != nil {
		s.logCheckFailure("gitlab unreachable", gitlabErr)
		s.writeUnready(resp, "gitlab unreachable")

		return
	}

	resp.WriteHeader(http.StatusOK)
}

// logCheckFailure passes a readiness failure to s.logError, if set.
func (s *Server) logCheckFailure(reason string, err error) {
	if s.logError != nil {
		s.logError(reason, err)
	}
}

// writeUnready answers 503 with reason as a plain-text body.
func (s *Server) writeUnready(w http.ResponseWriter, reason string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusServiceUnavailable)

	_, err := fmt.Fprintln(w, reason)
	if err != nil {
		s.logCheckFailure("failed to write readiness response", err)
	}
}
