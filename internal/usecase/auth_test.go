package usecase

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

func TestAuthVerifiesSignedToken(t *testing.T) {
	auth := testAuth()
	token, err := auth.SignToken("customer-1", domain.RoleCustomer)
	if err != nil {
		t.Fatal(err)
	}
	principal, err := auth.Verify(token)
	if err != nil {
		t.Fatal(err)
	}
	if principal.UserID != "customer-1" || principal.Role != domain.RoleCustomer {
		t.Fatalf("unexpected principal: %+v", principal)
	}
}

func TestAuthRejectsBadTokens(t *testing.T) {
	auth := testAuth()
	expired, _ := auth.signTokenAt("rider-1", domain.RoleRider, time.Now().Add(-48*time.Hour))
	otherKey, _ := NewAuth([]byte(strings.Repeat("y", 32))).SignToken("rider-1", domain.RoleRider)

	for name, token := range map[string]string{"expired": expired, "wrong key": otherKey, "garbage": "not-a-jwt"} {
		if _, err := auth.Verify(token); !errors.Is(err, domain.ErrUnauthenticated) {
			t.Errorf("%s: got %v, want ErrUnauthenticated", name, err)
		}
	}
}
