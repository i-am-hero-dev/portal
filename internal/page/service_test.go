package page

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// A service with no database: a lookup would panic.
func TestBySlug_RejectsMalformedWithoutLookup(t *testing.T) {
	s := &Service{}
	_, err := s.BySlug(context.Background(), "../etc/passwd")
	require.ErrorIs(t, err, ErrNotFound)
}
