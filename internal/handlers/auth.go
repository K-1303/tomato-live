package handlers

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/tomato-live/backend/internal/domain"
)

type TokenVerifier interface {
	Verify(rawToken string) (domain.Principal, error)
}

type principalKey struct{}

// RequireRole returns 401 without a valid token and 403 for other roles; the caller
// is then available through PrincipalFrom.
func RequireRole(auth TokenVerifier, roles ...domain.Role) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok {
				writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "A bearer token is required")
				return
			}
			principal, err := auth.Verify(raw)
			if err != nil {
				writeUseCaseError(w, err)
				return
			}
			if !slices.Contains(roles, principal.Role) {
				writeError(w, http.StatusForbidden, "FORBIDDEN", "This role cannot access the resource")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, principal)))
		})
	}
}

func PrincipalFrom(ctx context.Context) (domain.Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(domain.Principal)
	return p, ok
}
