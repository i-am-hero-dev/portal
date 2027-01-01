package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/errx"
)

// TestHandleMagicLinkRequest_RefusesTheDemoAddress: no sign-in mail goes to
// the shared demo account (HERO-259). The check runs before the registry or
// the sender are touched, so a bare Service is enough.
func TestHandleMagicLinkRequest_RefusesTheDemoAddress(t *testing.T) {
	svc := &Service{}
	for _, addr := range []string{demomode.Email, "  Demo@Demo.Iamhero.Invalid "} {
		_, err := svc.HandleMagicLinkRequest(context.Background(), addr)
		require.Error(t, err)
		require.Equal(t, 422, errx.HTTPStatus(err), "got %v", err)
		require.ErrorContains(t, err, "Try the demo")
	}
}

// TestLinkProvider_RefusesScopedAndDemoSessions: linking an OAuth identity
// lets its owner sign in with an unrestricted session, so an area-limited or
// demo session must not do it (HERO-325). The check runs before the registry.
func TestLinkProvider_RefusesScopedAndDemoSessions(t *testing.T) {
	svc := &Service{}
	scoped := areascope.With(context.Background(), &areascope.Scope{Areas: []string{"home"}})
	for name, ctx := range map[string]context.Context{"scoped": scoped, "demo": demomode.With(context.Background())} {
		err := svc.LinkProvider(ctx, "u1", "google", "code")
		require.Error(t, err, name)
		require.Equal(t, 403, errx.HTTPStatus(err), name)
	}
}
