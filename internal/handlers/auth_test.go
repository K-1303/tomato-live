package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

func TestRequireRoleRejectsWrongRole(t *testing.T) {
	secret := []byte(strings.Repeat("x", 32))
	token, err := SignToken("customer-1", domain.RoleCustomer, secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	handler := RequireRole(secret, domain.RoleRestaurant)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("handler must not be called for a disallowed role")
	}))
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("got status %d, want %d", response.Code, http.StatusForbidden)
	}
	if !strings.Contains(response.Body.String(), `"error":{"code":"FORBIDDEN"`) {
		t.Fatalf("unexpected error body: %s", response.Body.String())
	}
}

func TestRequireRoleRejectsExpiredToken(t *testing.T) {
	secret := []byte(strings.Repeat("x", 32))
	token, err := SignToken("rider-1", domain.RoleRider, secret, time.Now().Add(-48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	handler := RequireRole(secret, domain.RoleRider)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("handler must not be called for expired tokens")
	}))
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusUnauthorized {
		t.Fatalf("got status %d, want %d", response.Code, http.StatusUnauthorized)
	}
}
