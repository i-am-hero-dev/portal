package contextreview

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// An empty tenant is refused before any query (HERO-348); nil collections
// would panic if the guard were missing.
func TestReviewer_Review_EmptyTenantRejected(t *testing.T) {
	err := (&Reviewer{}).Review(context.Background(), Input{Name: "x"})
	require.Error(t, err)
}
