// Package handlers is the HTTP layer. A handler does four things and nothing
// else: decode the request, validate it, call one usecase, write the response.
// Business rules and SQL never appear here.
package handlers

import (
	"context"
	_ "embed"
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

//go:embed api/openapi.json
var openAPISpec []byte

//go:embed api/docs.html
var docsPage []byte

// Deps is everything the HTTP layer needs. Usecases are passed as interfaces.
type Deps struct {
	Ready       func(ctx context.Context) error // checks Postgres and Redis, for /healthz
	Auth        TokenVerifier                   // used by RequireRole on protected routes
	Actors      ActorsUsecase
	EvalEnabled bool // exposes the /api/eval/* test hooks
}

func NewRouter(d Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(recoverer)

	r.Get("/healthz", health(d.Ready))
	r.Get("/openapi.json", serve("application/json", openAPISpec))
	r.Get("/docs", serve("text/html; charset=utf-8", docsPage))

	r.Route("/api", func(r chi.Router) {
		if d.EvalEnabled {
			r.Post("/eval/actors", actorsHandler{d.Actors}.create)
		}
		// Next routes go here, one line each, for example:
		//   r.With(RequireRole(d.Auth, domain.RoleCustomer)).Post("/orders", orders.create)
	})

	r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "The requested resource was not found")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "The request method is not allowed")
	})
	return r
}

func serve(contentType string, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(body)
	}
}

func health(ready func(context.Context) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if ready != nil {
			if err := ready(ctx); err != nil {
				log.Printf("health check: %v", err)
				writeError(w, http.StatusServiceUnavailable, "DEPENDENCY_UNAVAILABLE", "A required service is unavailable")
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				log.Printf("panic serving %s %s: %v", r.Method, r.URL.Path, v)
				writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected error occurred")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
