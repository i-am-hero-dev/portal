package inboxtriage

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// An empty tenant is refused before any query (HERO-348); a nil Store would
// panic if the guard were missing.
func TestTriager_One_EmptyTenantRejected(t *testing.T) {
	err := (&Triager{}).One(context.Background(), Item{ID: "1", Content: "x"})
	require.Error(t, err)
}
