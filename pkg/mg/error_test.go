package mg

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestWrapError_NonWriteException_PassesThrough(t *testing.T) {
	// A plain error that is not a mongo.WriteException should be returned
	// unchanged, preserving the original error identity for callers that rely
	// on errors.Is / errors.As checks.
	original := errors.New("some generic error")

	result := WrapError(original)

	assert.Equal(t, original, result, "non-WriteException error must pass through unchanged")
}

func TestWrapError_WriteExceptionWithoutCode11000_PassesThrough(t *testing.T) {
	// A WriteException that carries an error code other than 11000 (duplicate
	// key) should not be treated as a conflict and must be returned as-is.
	source := mongo.WriteException{
		WriteErrors: mongo.WriteErrors{
			mongo.WriteError{Code: 999, Message: "some other write error"},
		},
	}

	result := WrapError(source)

	assert.False(t, errors.Is(result, ErrConflict),
		"WriteException with code 999 must not be wrapped as ErrConflict")
	assert.Equal(t, source, result,
		"WriteException without code 11000 must pass through unchanged")
}

func TestWrapError_WriteExceptionWithCode11000_WrapsAsErrConflict(t *testing.T) {
	// MongoDB signals a duplicate-key violation with error code 11000.  The
	// storage layer normalises this into ErrConflict so that callers do not
	// need to inspect raw MongoDB error codes.
	source := mongo.WriteException{
		WriteErrors: mongo.WriteErrors{
			mongo.WriteError{Code: 11000, Message: "duplicate key error"},
		},
	}

	result := WrapError(source)

	assert.True(t, errors.Is(result, ErrConflict),
		"WriteException with code 11000 must be wrapped as ErrConflict")
	assert.Contains(t, result.Error(), ErrConflict.Error(),
		"wrapped error message must contain the ErrConflict sentinel text")
	assert.Contains(t, result.Error(), source.Error(),
		"wrapped error message must also contain the original MongoDB error text")
}

func TestWrapError_ErrConflictSentinel(t *testing.T) {
	// Verify that ErrConflict itself is a stable sentinel value so that
	// callers can safely use errors.Is to detect conflicts.
	assert.Equal(t, "mongo: conflict", ErrConflict.Error())
}

func TestWrapError_WrappedErrorUnwrapsToErrConflict(t *testing.T) {
	// The wrapping uses fmt.Errorf with %w, which means errors.Is must be
	// able to unwrap the chain and find ErrConflict.
	source := mongo.WriteException{
		WriteErrors: mongo.WriteErrors{
			mongo.WriteError{Code: 11000, Message: "E11000 duplicate key"},
		},
	}

	result := WrapError(source)

	// Simulate what a caller in the service layer would do.
	assert.True(t, errors.Is(result, ErrConflict),
		"errors.Is must find ErrConflict through the wrapping chain")

	// The original message should still be accessible via the error string so
	// that logs carry actionable context.
	expected := fmt.Sprintf("%s. %s", ErrConflict.Error(), source.Error())
	assert.Equal(t, expected, result.Error())
}
