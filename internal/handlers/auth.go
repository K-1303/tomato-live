package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/tomato-live/backend/internal/domain"
)

type claims struct {
	Role domain.Role `json:"role"`
	jwt.RegisteredClaims
}

type Principal struct {
	UserID string
	Role   domain.Role
}

type principalKey struct{}

func SignToken(userID string, role domain.Role, secret []byte, now time.Time) (string, error) {
	if userID == "" || !validRole(role) || len(secret) < 32 {
		return "", errors.New("invalid token claims or signing secret")
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(24 * time.Hour)),
		},
	})
	return token.SignedString(secret)
}

func RequireRole(secret []byte, allowed ...domain.Role) func(http.Handler) http.Handler {
	roleSet := make(map[domain.Role]struct{}, len(allowed))
	for _, role := range allowed {
		roleSet[role] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			header := r.Header.Get("Authorization")
			if !strings.HasPrefix(header, "Bearer ") {
				writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "A bearer token is required")
				return
			}
			parsedClaims := &claims{}
			token, err := jwt.ParseWithClaims(strings.TrimPrefix(header, "Bearer "), parsedClaims,
				func(token *jwt.Token) (any, error) { return secret, nil },
				jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
			)
			if err != nil || token == nil || !token.Valid || parsedClaims.Subject == "" || !validRole(parsedClaims.Role) {
				writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "The bearer token is invalid or expired")
				return
			}
			if _, ok := roleSet[parsedClaims.Role]; !ok {
				writeError(w, http.StatusForbidden, "FORBIDDEN", "This role cannot access the resource")
				return
			}
			ctx := context.WithValue(r.Context(), principalKey{}, Principal{UserID: parsedClaims.Subject, Role: parsedClaims.Role})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func FromContext(ctx context.Context) (Principal, bool) {
	principal, ok := ctx.Value(principalKey{}).(Principal)
	return principal, ok
}

func validRole(role domain.Role) bool {
	switch role {
	case domain.RoleCustomer, domain.RoleRestaurant, domain.RoleRider, domain.RoleAdmin:
		return true
	default:
		return false
	}
}
