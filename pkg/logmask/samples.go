package logmask

import "strings"

// ShapeSamples returns fake secrets for the credential shapes in patterns, at
// least one per pattern (a pattern with variants, such as AWS AKIA and ASIA,
// has one sample each). Callers that redact with
// Shapes or Secrets run all of them in a table test, so a shape added here is
// tested everywhere at once. The values are made up and match no real account.
func ShapeSamples() []string {
	return []string{
		"ihr_" + strings.Repeat("a", 20),
		"sk-ant-api03-" + strings.Repeat("b", 20),
		"sk-" + strings.Repeat("c", 24),
		"ghp_" + strings.Repeat("d", 24),
		"github_pat_" + strings.Repeat("e", 24),
		"xoxb-1234567890-abcdef",
		"AKIA" + strings.Repeat("F", 16),
		"ASIA" + strings.Repeat("G", 16),
		"AIza" + strings.Repeat("h", 34),
		"eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0.SflKxwRJSMeKKF2QT4",
		"Bearer abcdef1234567890",
	}
}

// URLWithPassword is a URL whose userinfo holds a password, and the password.
func URLWithPassword() (url, password string) {
	return "https://bob:hunter22pw@github.com/a/b.git", "hunter22pw"
}
