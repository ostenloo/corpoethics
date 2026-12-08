// Package api serves the read-mostly JSON API under /v1 (spec 7).
package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/ostenloo/corpoethics/internal/db"
)

// Problem is an RFC 7807 error document. Every error the API returns is one of these,
// served as application/problem+json.
type Problem struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Instance string `json:"instance,omitempty"`
}

const problemBase = "https://corpoethics.dev/problems/"

// writeProblem sends an RFC 7807 document.
func writeProblem(w http.ResponseWriter, r *http.Request, status int, kind, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Del("ETag")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(Problem{
		Type:     problemBase + kind,
		Title:    title,
		Status:   status,
		Detail:   detail,
		Instance: r.URL.Path,
	})
}

func badRequest(w http.ResponseWriter, r *http.Request, detail string) {
	writeProblem(w, r, http.StatusBadRequest, "bad-request", "Invalid request", detail)
}

func notFound(w http.ResponseWriter, r *http.Request, detail string) {
	writeProblem(w, r, http.StatusNotFound, "not-found", "Not found", detail)
}

func unauthorized(w http.ResponseWriter, r *http.Request, detail string) {
	writeProblem(w, r, http.StatusUnauthorized, "unauthorized", "Unauthorized", detail)
}

func tooManyRequests(w http.ResponseWriter, r *http.Request, detail string) {
	writeProblem(w, r, http.StatusTooManyRequests, "rate-limited", "Too many requests", detail)
}

// serverError logs the cause and returns a document that does not leak it. A missing
// row is reported as a 404 rather than a 500.
func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, db.ErrNotFound) {
		notFound(w, r, "no such record")
		return
	}
	s.log.Error("request failed", "path", r.URL.Path, "method", r.Method, "err", err)
	writeProblem(w, r, http.StatusInternalServerError, "internal",
		"Internal error", "the request could not be completed")
}

// logValue keeps slog output tidy for request logging.
func logValue(r *http.Request) slog.Attr {
	return slog.Group("request", "method", r.Method, "path", r.URL.Path)
}
