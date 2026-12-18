package vault

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// TestAdmin_RefusesAreaLimitedCallers: listing, creating, re-issuing an enroll
// code and disabling a vault are owner-only (HERO-333). The check runs before
// the store is touched, so a bare Service is enough.
func TestAdmin_RefusesAreaLimitedCallers(t *testing.T) {
	s := &Service{}
	ctx := areascope.With(context.Background(), &areascope.Scope{Areas: []string{"home"}})

	_, err := s.List(ctx)
	require.Equal(t, 403, errx.HTTPStatus(err))
	_, _, err = s.Create(ctx, "notes")
	require.Equal(t, 403, errx.HTTPStatus(err))
	_, err = s.NewEnrollCode(ctx, "notes")
	require.Equal(t, 403, errx.HTTPStatus(err))
	err = s.SetDisabled(ctx, "notes", true)
	require.Equal(t, 403, errx.HTTPStatus(err))
}
