package metrics

import (
	"net/http"
	"strings"
	"time"
)

// unmatchedRoute labels requests no route matched.
const unmatchedRoute = "unmatched"

// Middleware counts and times every request next serves, labelled by the
// ServeMux pattern that matched.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: resp, status: http.StatusOK}

		next.ServeHTTP(recorder, req)

		route := routeLabel(req.Pattern)

		httpRequests.WithLabelValues(route, methodLabel(req.Method), statusCode(recorder.status)).Inc()
		httpDuration.WithLabelValues(route).Observe(time.Since(start).Seconds())
	})
}

// routeLabel returns a ServeMux pattern without its method prefix.
func routeLabel(pattern string) string {
	if pattern == "" {
		return unmatchedRoute
	}

	_, path, found := strings.Cut(pattern, " ")
	if found {
		return path
	}

	return pattern
}

// methodLabel returns method if it is a standard HTTP method, "other"
// otherwise.
func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace:
		return method
	default:
		return "other"
	}
}

// statusRecorder remembers the status a handler wrote.
type statusRecorder struct {
	http.ResponseWriter

	status      int
	wroteHeader bool
}

// WriteHeader records the status before passing it on.
func (r *statusRecorder) WriteHeader(status int) {
	if !r.wroteHeader {
		r.status = status
		r.wroteHeader = true
	}

	r.ResponseWriter.WriteHeader(status)
}

// Write marks the header as written before passing the body on.
func (r *statusRecorder) Write(body []byte) (int, error) {
	r.wroteHeader = true

	return r.ResponseWriter.Write(body) //nolint:wrapcheck // a transparent pass-through
}

// Unwrap returns the wrapped writer, for http.ResponseController.
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// Transport wraps base so every request through it to GitLab is counted and
// timed under client.
func Transport(client string, base http.RoundTripper) http.RoundTripper {
	return &transport{client: client, base: base}
}

type transport struct {
	base   http.RoundTripper
	client string
}

// RoundTrip performs and records one request.
func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := t.base.RoundTrip(req)

	gitlabDuration.WithLabelValues(t.client).Observe(time.Since(start).Seconds())

	if err != nil {
		gitlabRequests.WithLabelValues(t.client, methodLabel(req.Method), "error").Inc()

		return nil, err //nolint:wrapcheck // a RoundTripper must return its transport's error as is
	}

	gitlabRequests.WithLabelValues(t.client, methodLabel(req.Method), statusCode(resp.StatusCode)).Inc()

	return resp, nil
}
