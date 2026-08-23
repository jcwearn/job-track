// Package web is the HTTP surface: routing, middleware, and the handlers that
// turn form posts into store calls.
//
// There is no router dependency. Go 1.22's ServeMux matches on method and
// parses path wildcards, which is the entirety of what this program asked a
// router for.
//
// There is deliberately no authentication. This is meant to run somewhere
// already private -- a tailnet, a VPN, localhost -- where reaching the server
// at all is the access control, and a login would protect the same data from
// the same nobody.
//
// That is a deployment assumption, not a property of the code. Putting this on
// a public hostname without an auth layer in front exposes salary figures,
// recruiter contact details and, once ingestion is wired up, a mail provider
// refresh token.
package web

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/jcwearn/job-track/internal/store"
	"github.com/jcwearn/job-track/static"
)

// Options configures the server.
type Options struct {
	Store  *store.Store
	Logger *slog.Logger
}

// Server holds the handlers' dependencies.
type Server struct {
	store *store.Store
	log   *slog.Logger
}

// New builds a server.
func New(opts Options) *Server {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Server{store: opts.Store, log: log}
}

// Routes builds the router.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", s.handleBoard)

	mux.HandleFunc("GET /leads", s.handleLeadList)
	mux.HandleFunc("POST /leads", s.handleLeadCreate)
	mux.HandleFunc("GET /leads/new", s.handleLeadNew)
	mux.HandleFunc("GET /leads/{id}", s.handleLeadDetail)
	mux.HandleFunc("GET /leads/{id}/edit", s.handleLeadEdit)
	mux.HandleFunc("POST /leads/{id}/edit", s.handleLeadUpdate)
	mux.HandleFunc("DELETE /leads/{id}", s.handleLeadDelete)
	mux.HandleFunc("POST /leads/{id}/status", s.handleLeadStatus)
	mux.HandleFunc("POST /leads/{id}/activity", s.handleActivityCreate)

	mux.HandleFunc("GET /contacts", s.handleContacts)

	mux.HandleFunc("GET /settings", s.handleSettings)
	mux.HandleFunc("POST /settings", s.handleSettingsSave)
	mux.HandleFunc("POST /settings/rescore", s.handleRescore)

	mux.HandleFunc("POST /tasks", s.handleTaskCreate)
	mux.HandleFunc("POST /tasks/{id}/done", s.handleTaskDone)

	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /readyz", s.handleReady)
	mux.Handle("GET /static/", http.StripPrefix("/static/", staticHandler()))

	return recoverer(s.log)(requestLog(s.log)(limitBody(mux)))
}

// staticHandler serves the embedded assets.
//
// Vendored files carry their version in the filename, so they can be cached
// forever; a new htmx is a new path. The stylesheet and script do not, so they
// are revalidated on every load -- getting this backwards means debugging a
// stale page after a deploy.
func staticHandler() http.Handler {
	fs := http.FileServerFS(static.FS)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "vendor/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fs.ServeHTTP(w, r)
	})
}

// handleHealth answers as long as the process is running. Kubernetes restarts
// the pod on a liveness failure, so this deliberately does not touch the
// database: a database outage is not something a restart fixes, and wiring it
// in here turns one into a crash loop.
func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

// handleReady answers only when the database does, which is what readiness is
// for: take the pod out of the Service, leave it running.
func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Health(r.Context()); err != nil {
		s.log.Warn("readiness check failed", "error", err)
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}
