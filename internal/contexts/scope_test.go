package contexts

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// TestRegistryEdits_RefuseAreaLimitedCallers: Merge, Redescribe and Delete are
// tenant-wide (Merge rewrites tags on tasks of every area), so a token or
// session limited to areas gets 403 before anything is read (HERO-332).
func TestRegistryEdits_RefuseAreaLimitedCallers(t *testing.T) {
	s := &Service{}
	ctx := areascope.With(context.Background(), &areascope.Scope{Areas: []string{"home"}})

	_, err := s.Merge(ctx, "t1", "a", "b")
	require.Equal(t, 403, errx.HTTPStatus(err))
	_, err = s.Redescribe(ctx, "a", "a description that is long enough")
	require.Equal(t, 403, errx.HTTPStatus(err))
	require.Equal(t, 403, errx.HTTPStatus(s.Delete(ctx, "a")))
}
