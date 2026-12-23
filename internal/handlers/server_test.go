package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func newRequest(method, path, body string) *http.Request {
	return httptest.NewRequest(method, path, strings.NewReader(body))
}

func serveRequest(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func do(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	return serveRequest(h, newRequest(method, path, body))
}

func TestDocsAndOpenAPISpecAreServed(t *testing.T) {
	h := NewRouter(Deps{})
	for _, path := range []string{"/docs", "/openapi.json"} {
		if rec := do(h, http.MethodGet, path, ""); rec.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", path, rec.Code)
		}
	}
}

func TestUnknownRoutesUseErrorFormat(t *testing.T) {
	rec := do(NewRouter(Deps{}), http.MethodGet, "/missing", "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"error":{"code":"NOT_FOUND"`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

func TestHealthReportsDependencyFailure(t *testing.T) {
	down := NewRouter(Deps{Ready: func(context.Context) error { return errors.New("db down") }})
	if rec := do(down, http.MethodGet, "/healthz", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503", rec.Code)
	}
	up := NewRouter(Deps{Ready: func(context.Context) error { return nil }})
	if rec := do(up, http.MethodGet, "/healthz", ""); rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200", rec.Code)
	}
}

// openapi.json is hand-written; fail when a route is missing from it.
func TestEveryAPIRouteIsDocumentedInOpenAPI(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(openAPISpec, &spec); err != nil {
		t.Fatalf("openapi.json is not valid JSON: %v", err)
	}
	router := NewRouter(Deps{EvalEnabled: true}).(chi.Router)
	err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(route, "/api/") {
			return nil
		}
		if _, ok := spec.Paths[route][strings.ToLower(method)]; !ok {
			t.Errorf("%s %s is routed but missing from openapi.json", method, route)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
