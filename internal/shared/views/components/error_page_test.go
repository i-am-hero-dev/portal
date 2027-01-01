package components

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/tenant"
)

// The way on fits who looks at the page: Today means nothing without a
// session, and the demo's 403 tells the visitor to sign in.
func TestErrorPage_WayOn(t *testing.T) {
	signedIn := tenant.Set(context.Background(), "alice")
	for name, tc := range map[string]struct {
		ctx           context.Context //nolint:containedctx // the page reads the visitor from it
		today, signIn bool
	}{
		"signed out": {context.Background(), false, true},
		"signed in":  {signedIn, true, false},
		"demo":       {demomode.With(signedIn), true, true},
	} {
		t.Run(name, func(t *testing.T) {
			var b strings.Builder
			require.NoError(t, ErrorPage(403, "Forbidden", "No.").Render(tc.ctx, &b))
			assert.Equal(t, tc.today, strings.Contains(b.String(), `<a href="/today"`))
			assert.Equal(t, tc.signIn, strings.Contains(b.String(), `<a href="/login"`))
		})
	}
}
