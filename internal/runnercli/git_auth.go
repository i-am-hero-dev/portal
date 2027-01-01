package runnercli

import (
	"encoding/base64"
	"strings"
)

// gitAuth is the git environment that carries a GitHub App token as an
// extra HTTP header (never on the command line), plus a scrubber for text
// that may echo it.
type gitAuth struct {
	env     []string
	secrets []string
}

// newGitAuth builds the extraheader environment for tok. The header holds
// the token base64-encoded, so both forms are secrets: with
// GIT_CURL_VERBOSE=1 in the host environment git prints the encoded header
// into its stderr, which would reach logs and the "needs PR" reason
// (HERO-213).
func newGitAuth(tok string) gitAuth {
	enc := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + tok))
	return gitAuth{
		env:     gitConfigEnv("credential.helper", "", "http.https://github.com/.extraheader", "AUTHORIZATION: basic "+enc),
		secrets: []string{enc, tok},
	}
}

// scrub replaces the token and its encoded header value in s. The encoded
// form goes first: it contains no raw token, but a raw token must never
// be cut out of a longer secret before the longer one is matched.
func (a gitAuth) scrub(s string) string {
	for _, sec := range a.secrets {
		if sec != "" {
			s = strings.ReplaceAll(s, sec, "***")
		}
	}
	return s
}
