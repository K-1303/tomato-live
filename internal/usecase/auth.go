package usecase

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/tomato-live/backend/internal/domain"
)

type tokenClaims struct {
	Role domain.Role `json:"role"`
	jwt.RegisteredClaims
}

// Auth issues and verifies JWTs. It only answers "who is this"; whether that
// role may call an endpoint is checked by the handler, and whether the user
// owns a resource is checked by the usecase that loads it.
type Auth struct {
	secret []byte
}

func NewAuth(secret []byte) *Auth {
	return &Auth{secret: append([]byte(nil), secret...)}
}

func (a *Auth) SignToken(userID string, role domain.Role) (string, error) {
	return a.signTokenAt(userID, role, time.Now())
}

func (a *Auth) signTokenAt(userID string, role domain.Role, now time.Time) (string, error) {
	if userID == "" || !role.Valid() || len(a.secret) < 32 {
		return "", errors.New("invalid token claims or signing secret")
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, tokenClaims{
		Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(24 * time.Hour)),
		},
	})
	return token.SignedString(a.secret)
}

// Verify returns the caller identified by a token, or an ErrUnauthenticated error.
func (a *Auth) Verify(rawToken string) (domain.Principal, error) {
	claims := &tokenClaims{}
	token, err := jwt.ParseWithClaims(rawToken, claims, func(*jwt.Token) (any, error) {
		return a.secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil || !token.Valid || claims.Subject == "" || !claims.Role.Valid() {
		return domain.Principal{}, domain.NewError(domain.ErrUnauthenticated, "The bearer token is invalid or expired")
	}
	return domain.Principal{UserID: claims.Subject, Role: claims.Role}, nil
}
