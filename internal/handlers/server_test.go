package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func do(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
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
