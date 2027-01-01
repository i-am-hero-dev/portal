// Package errx provides domain error types with HTTP status code mapping.
package errx

import (
	"errors"
	"net/http"
)

// Kind represents the category of an error.
type Kind int

// Error kinds for domain errors.
const (
	KindNotFound Kind = iota
	KindValidation
	KindForbidden
	KindConflict
	KindUnauthorized
	KindInternal
	KindRateLimited
)

// Error is a domain error with a kind and message.
type Error struct {
	kind    Kind
	message string
	cause   error
	field   string
}

func (e *Error) Error() string {
	if e.cause != nil {
		return e.message + ": " + e.cause.Error()
	}
	return e.message
}

// Unwrap returns the underlying cause.
func (e *Error) Unwrap() error { return e.cause }

// Is makes a sentinel match its wrapped copies: ErrX.Wrap(detail) is still
// errors.Is(err, ErrX), so a message can carry detail without breaking
// callers that test for the sentinel.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.kind == e.kind && t.message == e.message
}

// Kind returns the error kind.
func (e *Error) Kind() Kind { return e.kind }

// Wrap wraps an underlying error with domain context.
func (e *Error) Wrap(err error) *Error {
	return &Error{kind: e.kind, message: e.message, cause: err, field: e.field}
}

// On names the form field the error is about, so that a form can show the
// message next to it.
func (e *Error) On(field string) *Error {
	return &Error{kind: e.kind, message: e.message, cause: e.cause, field: field}
}

// Field is the form field given with On, or "".
func (e *Error) Field() string { return e.field }

// NotFound creates a not-found domain error.
func NotFound(msg string) *Error {
	return &Error{kind: KindNotFound, message: msg}
}

// Validation creates a validation domain error.
func Validation(msg string) *Error {
	return &Error{kind: KindValidation, message: msg}
}

// Forbidden creates a forbidden domain error.
func Forbidden(msg string) *Error {
	return &Error{kind: KindForbidden, message: msg}
}

// Conflict creates a conflict domain error.
func Conflict(msg string) *Error {
	return &Error{kind: KindConflict, message: msg}
}

// RateLimited creates a too-many-requests domain error (HTTP 429).
func RateLimited(msg string) *Error {
	return &Error{kind: KindRateLimited, message: msg}
}

// Unauthorized creates an unauthorized domain error.
func Unauthorized(msg string) *Error {
	return &Error{kind: KindUnauthorized, message: msg}
}

// Internal creates an internal domain error.
func Internal(msg string) *Error {
	return &Error{kind: KindInternal, message: msg}
}

// IsDomainError returns true if the error (or any wrapped error) is an errx.Error.
// Use this to distinguish domain/business errors from infrastructure errors
// (e.g., database failures, network timeouts).
func IsDomainError(err error) bool {
	var e *Error
	return errors.As(err, &e)
}

// HTTPStatus returns the HTTP status code for the given error.
func HTTPStatus(err error) int {
	var e *Error
	if errors.As(err, &e) {
		switch e.kind {
		case KindNotFound:
			return http.StatusNotFound
		case KindValidation:
			return http.StatusUnprocessableEntity
		case KindForbidden:
			return http.StatusForbidden
		case KindConflict:
			return http.StatusConflict
		case KindUnauthorized:
			return http.StatusUnauthorized
		case KindInternal:
			return http.StatusInternalServerError
		case KindRateLimited:
			return http.StatusTooManyRequests
		}
	}
	return http.StatusInternalServerError
}

// ErrorCode returns a machine-readable error code string.
func ErrorCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		switch e.kind {
		case KindNotFound:
			return "NOT_FOUND"
		case KindValidation:
			return "VALIDATION_ERROR"
		case KindForbidden:
			return "FORBIDDEN"
		case KindConflict:
			return "CONFLICT"
		case KindUnauthorized:
			return "UNAUTHORIZED"
		case KindInternal:
			return "INTERNAL_ERROR"
		case KindRateLimited:
			return "RATE_LIMITED"
		}
	}
	return "INTERNAL_ERROR"
}
