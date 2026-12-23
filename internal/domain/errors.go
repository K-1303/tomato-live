package domain

import (
	"errors"
	"fmt"
)

// Kinds of expected, client-facing failures. Every layer returns an *AppError
// carrying one of these; the handler maps the kind to an HTTP status.
var (
	ErrInvalid         = errors.New("invalid")
	ErrUnauthenticated = errors.New("unauthenticated")
	ErrForbidden       = errors.New("forbidden")
	ErrNotFound        = errors.New("not found")
	ErrConflict        = errors.New("conflict")
)

// AppError is an expected failure whose message is safe to show to the client.
// Any other error is treated as a bug: logged, and returned as a generic 500.
type AppError struct {
	Kind    error
	Message string
}

func (e *AppError) Error() string { return e.Message }
func (e *AppError) Unwrap() error { return e.Kind }

func NewError(kind error, format string, args ...any) *AppError {
	return &AppError{Kind: kind, Message: fmt.Sprintf(format, args...)}
}
