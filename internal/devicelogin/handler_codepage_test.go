package devicelogin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

// The code page is what /approve opens inside the
// installed app (iOS opens a scanned QR in Safari, not there): a big code
// field and the in-page QR scanner.
func TestCodePage_HasCodeFieldAndScanner(t *testing.T) {
	e := newEnv(t)
	req := httptest.NewRequest(http.MethodGet, "/approve", nil)
	req.Header.Set("X-Test-User", ownerID.Hex())
	code, body, _ := e.do(t, req)
	require.Equal(t, http.StatusOK, code)
	for _, want := range []string{
		`autocapitalize="characters"`, `inputmode="text"`, `name="code"`, // phone keyboard: letters, upper case
		`data-scan-open`, `data-scan-video`, `data-scan-msg`, // scanner parts static/js/scan.js drives
		`/static/js/scan.js`,
		// same card as the Computers page, inside the dashboard under Access
		`Approve a sign-in`, `Continue`, `data-testid="access-back"`, `help-approve`, `class="t-note"`,
	} {
		require.Contains(t, body, want)
	}
}

// The scanner only ever navigates to /approve?l=<32 hex>, but the server does
// not trust that: any other l is "no sign-in is waiting", never an error page
// that echoes it.
func TestApprovePage_RejectsMalformedLookupFromTheScanner(t *testing.T) {
	e := newEnv(t)
	for _, l := range []string{"nothex", "<script>alert(1)</script>", "../../etc", "A1B2C3D4A1B2C3D4A1B2C3D4A1B2C3D4"} {
		req := httptest.NewRequest(http.MethodGet, "/approve?l="+url.QueryEscape(l), nil)
		req.Header.Set("X-Test-User", ownerID.Hex())
		code, body, _ := e.do(t, req)
		require.Equal(t, http.StatusNotFound, code, l)
		require.Contains(t, body, "No sign-in is waiting for that code", l)
		require.NotContains(t, body, "<script>alert(1)", l)
	}
}
