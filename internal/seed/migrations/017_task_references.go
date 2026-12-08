package migrations

import (
	"context"

	"iamhero.dev/internal/seed"
)

// TaskReferences is a no-op migration for documentation and numbering consistency.
// No actual migration is needed because BSON unmarshalling returns nil/empty slice
// for missing "references" fields — existing task documents automatically get
// an empty references array when decoded.
func TaskReferences() seed.Migration {
	return seed.Migration{
		Version:     17,
		Description: "task references (no-op: BSON defaults handle missing field)",
		Up: func(_ context.Context) error {
			return nil
		},
	}
}
