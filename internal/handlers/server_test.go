package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDocsAndOpenAPISpecAreServed(t *testing.T) {
	handler := (Server{}).Handler()
	for _, path := range []string{"/docs", "/openapi.json"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", path, response.Code)
		}
	}
}

func TestUnknownRoutesUseConsistentErrorEnvelope(t *testing.T) {
	response := httptest.NewRecorder()
	(Server{}).Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/missing", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("got status %d, want %d", response.Code, http.StatusNotFound)
	}
	if !strings.Contains(response.Body.String(), `"error":{"code":"NOT_FOUND"`) {
		t.Fatalf("unexpected error body: %s", response.Body.String())
	}
}
