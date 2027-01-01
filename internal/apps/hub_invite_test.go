package apps

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

// Another site cannot join a shared tenant for a signed-in person: the invite
// link is public, and the hub's cross-origin wall still stands before it.
func TestHubInvite_AnotherSiteCannotJoin(t *testing.T) {
	app := bootNoDatabase(t)
	req := httptest.NewRequest(http.MethodPost, "/invite", strings.NewReader("t="+strings.Repeat("ab", 32)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", "session_id=x")
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
}
