package runnercli

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGitAuth_ScrubsTokenAndEncodedHeader(t *testing.T) {
	a := newGitAuth("ghs_secret123")
	enc := base64.StdEncoding.EncodeToString([]byte("x-access-token:ghs_secret123"))
	require.Contains(t, strings.Join(a.env, "\n"), enc, "the header is in the git environment")

	// What GIT_CURL_VERBOSE=1 prints, and what a plain error may echo.
	msg := "> Authorization: basic " + enc + "\nfatal: bad token ghs_secret123"
	got := a.scrub(msg)
	require.NotContains(t, got, enc)
	require.NotContains(t, got, "ghs_secret123")
	require.Contains(t, got, "***")

	require.Equal(t, "nothing here", gitAuth{}.scrub("nothing here"), "no token: nothing to scrub")
}
