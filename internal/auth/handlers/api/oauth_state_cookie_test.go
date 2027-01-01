package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

// withStateCookie makes the request come from the browser that started the sign-in.
func withStateCookie(req *http.Request, state string) {
	req.AddCookie(&http.Cookie{Name: "oauth_state", Value: state}) //nolint:gosec // request cookie in a test
}

// TestOAuthCallback_StateCookie: a callback whose state is valid in Redis but
// not bound to the browser (login CSRF) is refused before anything is looked up.
func TestOAuthCallback_StateCookie(t *testing.T) {
	cases := []struct {
		name   string
		cookie string // "" = no cookie
	}{
		{"no cookie", ""},
		{"cookie of another login", "other-state"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := newMockAuthService(t) // no expectations: nothing may be called
			app := newTestApp(svc, newGithubRegistry())

			req := httptest.NewRequest(http.MethodGet, "/auth/github/callback?code=abc&state=valid-state", nil)
			if tc.cookie != "" {
				withStateCookie(req, tc.cookie)
			}
			resp, err := app.Test(req, dockertool.RequestLimit)
			require.NoError(t, err)
			defer resp.Body.Close()

			assert.Equal(t, "/login?error=failed", resp.Header.Get("Location"))
		})
	}
}
