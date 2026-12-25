// Package handlers is the HTTP layer: decode, validate, call one usecase, respond.
// No business rules or SQL.
package handlers

import (
	"context"
	_ "embed"
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tomato-live/backend/internal/domain"
)

//go:embed api/openapi.json
var openAPISpec []byte

//go:embed api/docs.html
var docsPage []byte

type Deps struct {
	Ready       func(ctx context.Context) error // for /healthz
	Auth        TokenVerifier
	Actors      ActorsUsecase
	Orders      OrdersUsecase
	Payments    PaymentsUsecase
	Locations   LocationsUsecase
	Dispatch    DispatchUsecase
	Tracking    TrackingUsecase
	Support     SupportUsecase
	EvalEnabled bool // /api/eval/* test hooks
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
		orders := ordersHandler{d.Orders}
		anyRole := RequireRole(d.Auth, domain.RoleCustomer, domain.RoleRestaurant, domain.RoleRider, domain.RoleAdmin)
		r.With(RequireRole(d.Auth, domain.RoleCustomer)).Post("/orders", orders.create)
		r.With(anyRole).Get("/orders/{id}", orders.get)
		r.With(anyRole).Post("/orders/{id}/status", orders.updateStatus)
		r.With(anyRole).Post("/support/ask", supportHandler{d.Support}.ask)
		r.With(RequireRole(d.Auth, domain.RoleCustomer, domain.RoleAdmin)).Get("/orders/{id}/track", trackHandler{d.Tracking, heartbeatEvery}.track)
		r.Post("/payments/webhook", paymentsHandler{d.Payments}.webhook)
		riderOnly := RequireRole(d.Auth, domain.RoleRider)
		offers := offersHandler{d.Dispatch}
		r.With(riderOnly).Post("/riders/{id}/location", ridersHandler{d.Locations}.location)
		r.With(riderOnly).Get("/riders/{id}/offers", offers.list)
		r.With(riderOnly).Post("/riders/{id}/offers/{offerId}/accept", offers.accept)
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
