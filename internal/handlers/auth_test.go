package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

func TestRequireRole(t *testing.T) {
	auth := usecase.NewAuth([]byte(strings.Repeat("x", 32)))
	customer, _ := auth.SignToken("customer-1", domain.RoleCustomer)

	tests := []struct {
		name       string
		header     string
		allow      domain.Role
		wantStatus int
	}{
		{"no header", "", domain.RoleCustomer, http.StatusUnauthorized},
		{"garbage token", "Bearer not-a-jwt", domain.RoleCustomer, http.StatusUnauthorized},
		{"wrong role", "Bearer " + customer, domain.RoleRestaurant, http.StatusForbidden},
		{"right role", "Bearer " + customer, domain.RoleCustomer, http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var caller domain.Principal
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				caller, _ = PrincipalFrom(r.Context())
			})
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			RequireRole(auth, tc.allow)(next).ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("got %d, want %d", rec.Code, tc.wantStatus)
			}
			if tc.wantStatus == http.StatusOK && caller.UserID != "customer-1" {
				t.Fatalf("principal not set on context: %+v", caller)
			}
			if tc.wantStatus != http.StatusOK && !strings.Contains(rec.Body.String(), `"error":{"code"`) {
				t.Fatalf("expected error format, got %s", rec.Body)
			}
		})
	}
}
