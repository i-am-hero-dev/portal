package mg

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

// EnsureIndexes creates indexes on a collection, automatically dropping and
// recreating any that conflict with existing indexes (same name, different spec).
func EnsureIndexes(ctx context.Context, collection *mongo.Collection, indexes []mongo.IndexModel) ([]string, error) {
	names, err := collection.Indexes().CreateMany(ctx, indexes)
	if err == nil {
		return names, nil
	}

	if !isIndexConflict(err) {
		return nil, err
	}

	if dropErr := dropConflictingIndexes(ctx, collection, indexes, err); dropErr != nil {
		return nil, fmt.Errorf("drop conflicting indexes: %w", dropErr)
	}

	return collection.Indexes().CreateMany(ctx, indexes)
}

// mongoIndexConflictCode is the MongoDB error code for IndexKeySpecsConflict.
// See: https://www.mongodb.com/docs/manual/reference/error-codes/
const mongoIndexConflictCode = 86

func isIndexConflict(err error) bool {
	var cmdErr mongo.CommandError
	if errors.As(err, &cmdErr) {
		return cmdErr.Code == mongoIndexConflictCode
	}
	return strings.Contains(err.Error(), "IndexKeySpecsConflict")
}

func dropConflictingIndexes(ctx context.Context, collection *mongo.Collection, _ []mongo.IndexModel, originalErr error) error {
	// Extract conflicting index name from error and drop only that index.
	// Falls back to dropping all non-_id indexes if name extraction fails.
	if name := extractConflictingIndexName(originalErr); name != "" {
		if err := collection.Indexes().DropOne(ctx, name); err != nil {
			return fmt.Errorf("drop index %q: %w", name, err)
		}
		return nil
	}

	if err := collection.Indexes().DropAll(ctx); err != nil {
		return fmt.Errorf("drop indexes: %w", err)
	}
	return nil
}

func extractConflictingIndexName(err error) string {
	msg := err.Error()
	// MongoDB error format: "...existing index: <name>..." or "Index with name: <name> already exists..."
	for _, prefix := range []string{"existing index: ", "Index with name: "} {
		if idx := strings.Index(msg, prefix); idx >= 0 {
			rest := msg[idx+len(prefix):]
			if end := strings.IndexAny(rest, " ,}"); end > 0 {
				return rest[:end]
			}
		}
	}
	return ""
}
