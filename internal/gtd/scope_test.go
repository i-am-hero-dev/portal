package gtd

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/areascope"
)

func TestOwnerWideSettings_DeniedToScopedToken(t *testing.T) {
	ctx := areascope.With(context.Background(), &areascope.Scope{Areas: []string{"Work"}})
	svc := &Service{}

	require.Error(t, svc.SetTagHold(ctx, "home", true))
	_, err := svc.SavePerspective(ctx, "p", Filter{View: "today"})
	require.Error(t, err)
	require.Error(t, svc.DeletePerspective(ctx, "000000000000000000000000"))
}
