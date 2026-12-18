package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"iamhero.dev/internal/agentevent/model"
)

// What the hook client masked before it shared the rule must still be masked,
// by the hook and by the hub, whatever the shared shape list says.
func TestRedact_KeepsEverythingTheOldHookMasked(t *testing.T) {
	cases := []struct{ name, in, secret string }{
		{"sk- from 16 characters", "sk-abcdefghijklmnop", "abcdefghijklmnop"},
		{"sk- upper case", "SK-ABCDEFGHIJKLMNOP12", "ABCDEFGHIJKLMNOP12"},
		{"gh token upper case", "GHP_ABCDEFGHIJKLMNOPQRSTU", "ABCDEFGHIJKLMNOPQRSTU"},
		{"aws key lower case", "akiaabcdefghijklmnop", "abcdefghijklmnop"},
		{"slack token upper case", "XOXB-1234567890-ABC", "1234567890-ABC"},
		{"sk- inside a word", "xsk-abcdefghijklmnopqr", "abcdefghijklmnopqr"},
		{"iamhero token upper case", "IHR_ABCDEFGHIJKLMNOPQR", "ABCDEFGHIJKLMNOPQR"},
		{"opaque user with a dummy password", "https://Zk3Qw9opaqueTok:x-oauth-basic@github.com/a/b.git", "Zk3Qw9opaqueTok"},
		{"opaque user alone", "https://Zk3Qw9opaqueTok@github.com/a/b.git", "Zk3Qw9opaqueTok"},
		{"opaque user in an ssh url", "ssh://Zk3Qw9opaqueTok@github.com/a/b.git", "Zk3Qw9opaqueTok"},
		{"ssh user with a password", "ssh://git:hunter22pw@github.com/a/b.git", "hunter22pw"},
		{"password half", "https://bob:hunter22pw@github.com/a/b.git", "hunter22pw"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := model.Redact("see " + tc.in + " end")
			assert.NotContains(t, out, tc.secret)
		})
	}
	// The scheme and host stay, and an ssh user name is not a secret.
	assert.Equal(t, "https://"+model.Redacted+"@github.com/a/b.git", model.Redact("https://Zk3Qw9opaqueTok:x-oauth-basic@github.com/a/b.git"))
	assert.Equal(t, "ssh://git@github.com/a/b.git", model.Redact("ssh://git@github.com/a/b.git"))
}
