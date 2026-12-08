package logmask

import (
	"strings"
	"testing"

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
		{"anthropic key", "key sk-ant-api03-AAAAAAAAAAAAAAAAAAAA end", "key *** end"},
		{"github token", "ghp_abcdefghijklmnopqrstuvwxyz0123456789", "***"},
		{"fine-grained github token", "github_pat_11ABCDEFG0abcdefghijklmnop_xyz", "***"},
		{"slack token", "xoxb-1234567890-abcdefghij", "***"},
		{"aws key id", "AKIAIOSFODNN7EXAMPLE", "***"},
		{"bearer header", "Authorization: Bearer abc.def-ghi_jkl123456", "Authorization: ***"},
		{"jwt", "eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0.SflKxwRJSMeKKF2QT4", "***"},
		{"password in a URL", "git clone https://bob:hunter22@github.com/a/b", "git clone https://bob:***@github.com/a/b"},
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
