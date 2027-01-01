package logmask

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMasker_Line(t *testing.T) {
	m := New("s3cr3t-run-value", `quo"te\back`, "short")
	tests := []struct {
		name, in, want string
	}{
		{"a known value", "using s3cr3t-run-value now", "using *** now"},
		{"a known value twice", "s3cr3t-run-value s3cr3t-run-value", "*** ***"},
		{"the JSON-escaped form of a value", `{"command":"echo quo\"te\\back"}`, `{"command":"echo ***"}`},
		{"a value under the minimum is left alone", "this is short", "this is short"},
		{"iamhero token", "ihr_abcdefghijklmnopqrstuvwx", "***"},
		{"runner token", "ihrn_abcdefghijklmnopqrstuvwx", "***"},
		{"refresh token", "ihrr_abcdefghijklmnopqrstuvwx", "***"},
		{"webhook token", "ihk_abcdefghijklmnopqrstuvwx", "***"},
		{"vault token", "ihv_abcdefghijklmnopqrstuvwx", "***"},
		{"anthropic key", "key sk-ant-api03-AAAAAAAAAAAAAAAAAAAA end", "key *** end"},
		{"github token", "ghp_abcdefghijklmnopqrstuvwxyz0123456789", "***"},
		{"fine-grained github token", "github_pat_11ABCDEFG0abcdefghijklmnop_xyz", "***"},
		{"slack token", "xoxb-1234567890-abcdefghij", "***"},
		{"aws key id", "AKIAIOSFODNN7EXAMPLE", "***"},
		{"bearer header", "Authorization: Bearer abc.def-ghi_jkl123456", "Authorization: ***"},
		{"jwt", "eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0.SflKxwRJSMeKKF2QT4", "***"},
		{"password in a URL", "git clone https://bob:hunter22@github.com/a/b", "git clone https://***@github.com/a/b"},
		{"name = value", "API_KEY=abcdef123456", "API_KEY=***"},
		{"name: value in JSON", `"password": "hunter2hunter2"`, `"password": "***"`},
		{"plain prose is untouched", "the token count is high; max_tokens=4096", "the token count is high; max_tokens=4096"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, m.Line(tt.in))
		})
	}
}

func TestMasker_PrivateKeyBlockIsDroppedWhole(t *testing.T) {
	m := New()
	in := "before\n-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\nMORESECRETBASE64==\n-----END OPENSSH PRIVATE KEY-----\nafter"
	got := m.Text(in)
	require.NotContains(t, got, "b3BlbnNz")
	require.NotContains(t, got, "MORESECRET")
	require.True(t, strings.HasPrefix(got, "before\n"))
	require.True(t, strings.HasSuffix(got, "\nafter"), "text after the block is kept")

	// A block that straddles two flushes (two calls) stays masked.
	m = New()
	require.NotContains(t, m.Line("-----BEGIN RSA PRIVATE KEY-----"), "RSA")
	require.NotContains(t, m.Line("MIIEowIBAAKCAQEA"), "MIIE")
	m.Line("-----END RSA PRIVATE KEY-----")
	require.Equal(t, "visible", m.Line("visible"))
}

// Every credential pattern has a sample, and Secrets redacts every sample: a new
// pattern without a sample fails here, so no caller's table can miss it.
func TestShapeSamples_CoverEveryPatternAndAreRedacted(t *testing.T) {
	samples := ShapeSamples()
	for i, re := range patterns {
		hit := false
		for _, s := range samples {
			hit = hit || re.MatchString(s)
		}
		assert.True(t, hit, "pattern %d has no sample", i)
	}
	for _, s := range samples {
		out := Secrets("before "+s+" after", "[X]")
		assert.Equal(t, "before [X] after", out, s)
	}
	u, pw := URLWithPassword()
	assert.NotContains(t, Secrets(u, "[X]"), pw)
}

// The whole URL userinfo goes, whichever half holds the secret; an ssh user
// name stays, and the host is never touched.
func TestShapes_WholeUserinfoIsMasked(t *testing.T) {
	for in, want := range map[string]string{ //nolint:gosec // made-up credentials, the test is about masking them
		"https://Zk3Qw9opaque:x-oauth-basic@github.com/a/b": "https://X@github.com/a/b",
		"https://Zk3Qw9opaque@github.com/a/b":               "https://X@github.com/a/b",
		"https://bob:@github.com/a/b":                       "https://X@github.com/a/b",
		"ssh://git@github.com/a/b":                          "ssh://git@github.com/a/b",
		"ssh://ghp_abcdefghijk@github.com/a/b":              "ssh://X@github.com/a/b",
		"ssh://Zk3Qw9opaque@github.com/a/b":                 "ssh://X@github.com/a/b",
		"ssh://Git@github.com/a/b":                          "ssh://X@github.com/a/b",
		"ssh://git:pw@github.com/a/b":                       "ssh://X@github.com/a/b",
		"https://github.com/a/b@c":                          "https://github.com/a/b@c",
	} {
		if got := Shapes(in, "X"); got != want {
			t.Errorf("Shapes(%q) = %q, want %q", in, got, want)
		}
		if got := New().Line(in); got != strings.ReplaceAll(want, "X", "***") {
			t.Errorf("Line(%q) = %q", in, got)
		}
	}
}
