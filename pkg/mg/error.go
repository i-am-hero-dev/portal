// Package mg provides MongoDB session management and error handling utilities.
package mg

import (
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Sentinel errors for MongoDB operations.
var (
	// ErrConnection indicates a failure to connect to MongoDB.
	ErrConnection = errors.New("mongo: failed to connect")
	// ErrConflict indicates a duplicate key conflict.
	ErrConflict = errors.New("mongo: conflict")
)

// WrapError wraps a MongoDB write exception into a sentinel error when applicable.
func WrapError(source error) error {
	var writeException mongo.WriteException

	if errors.As(source, &writeException) {
		if writeException.HasErrorCode(11000) {
			return fmt.Errorf("%w. %s", ErrConflict, source.Error())
		}
	}

	return source
}
