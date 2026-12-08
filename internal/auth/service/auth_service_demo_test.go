package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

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
