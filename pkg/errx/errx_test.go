package errx

import (
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNotFound(t *testing.T) {
	err := NotFound("user not found")
	assert.Equal(t, "user not found", err.Error())
	assert.Equal(t, KindNotFound, err.Kind())
	assert.Equal(t, http.StatusNotFound, HTTPStatus(err))
	assert.Equal(t, "NOT_FOUND", ErrorCode(err))
}

func TestValidation(t *testing.T) {
	err := Validation("invalid email")
	assert.Equal(t, KindValidation, err.Kind())
	assert.Equal(t, http.StatusUnprocessableEntity, HTTPStatus(err))
	assert.Equal(t, "VALIDATION_ERROR", ErrorCode(err))
}

func TestForbidden(t *testing.T) {
	err := Forbidden("access denied")
	assert.Equal(t, KindForbidden, err.Kind())
	assert.Equal(t, http.StatusForbidden, HTTPStatus(err))
}

func TestUnauthorized(t *testing.T) {
	err := Unauthorized("auth required")
	assert.Equal(t, KindUnauthorized, err.Kind())
	assert.Equal(t, http.StatusUnauthorized, HTTPStatus(err))
	assert.Equal(t, "UNAUTHORIZED", ErrorCode(err))
}

func TestConflict(t *testing.T) {
	err := Conflict("duplicate entry")
	assert.Equal(t, KindConflict, err.Kind())
	assert.Equal(t, http.StatusConflict, HTTPStatus(err))
}

func TestRateLimited(t *testing.T) {
	err := RateLimited("slow down")
	assert.Equal(t, KindRateLimited, err.Kind())
	assert.Equal(t, http.StatusTooManyRequests, HTTPStatus(err))
	assert.Equal(t, "RATE_LIMITED", ErrorCode(err))
}

func TestInternal(t *testing.T) {
	err := Internal("unexpected error")
	assert.Equal(t, KindInternal, err.Kind())
	assert.Equal(t, http.StatusInternalServerError, HTTPStatus(err))
}

func TestWrap(t *testing.T) {
	cause := errors.New("db connection failed")
	err := NotFound("user not found").Wrap(cause)
	assert.Equal(t, "user not found: db connection failed", err.Error())
	assert.ErrorIs(t, err, cause)
	assert.Equal(t, KindNotFound, err.Kind())
}

func TestHTTPStatus_UnknownError(t *testing.T) {
	err := errors.New("plain error")
	assert.Equal(t, http.StatusInternalServerError, HTTPStatus(err))
	assert.Equal(t, "INTERNAL_ERROR", ErrorCode(err))
}

func TestError_IsMatchesWrappedSentinel(t *testing.T) {
	sentinel := Validation("invalid status transition")
	wrapped := sentinel.Wrap(errors.New("cannot move todo → review"))
	assert.ErrorIs(t, wrapped, sentinel)
	assert.NotErrorIs(t, wrapped, Validation("other"))
	assert.NotErrorIs(t, wrapped, NotFound("invalid status transition"), "kind must match too")
}
