package logmask

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// secretsUngated is the rule as it was before the gates: every expression on
// every text. It is the reference the gated Secrets must agree with.
func secretsUngated(s, mark string) string {
	s = legacyShapesRe.ReplaceAllString(secretRe.ReplaceAllString(s, mark), mark)
	for _, re := range patterns {
		s = re.ReplaceAllString(s, mark)
	}
	return maskUserinfo(s, mark)
}

func TestSecrets_GateChangesNothing(t *testing.T) {
	pieces := append([]string{
		"hello world", "token: abc123", "API_KEY=zzz", "ſecret=1", "TOKEN=1", "paſſword: x",
		"Authorization: Bearer abcdefghijklmnop", "https://bob:pw@example.com/x", "ssh://TOKEN12345@host",
		"-----BEGIN RSA PRIVATE KEY-----\nabc\n-----END RSA PRIVATE KEY-----",
		"SK-abcdefghijklmnopqrstuv", "GHP_" + strings.Repeat("a", 24), "akia" + strings.Repeat("B", 16),
		"ihr_" + strings.Repeat("a", 20), "ihrn_" + strings.Repeat("a", 20), "IHV_" + strings.Repeat("a", 20),
		"eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0.SflKxwRJSMeKKF2QT4", "xoxb-1234567890-abcdef", "AIza" + strings.Repeat("h", 34),
		"plain text with an @ sign and a :// in it", "mail me at a@b.c", "дякую, ключ=секрет", "\n", " ",
		"Kelvin K sign token", "tokeN", "pAsSwD=1",
	}, ShapeSamples()...)
	rng := rand.New(rand.NewSource(7)) //nolint:gosec // a fixed seed for a repeatable test, not a secret
	for i := 0; i < 5000; i++ {
		var b strings.Builder
		for n := rng.Intn(6) + 1; n > 0; n-- {
			b.WriteString(pieces[rng.Intn(len(pieces))])
			b.WriteString([]string{" ", "\n", "", "\"", ": "}[rng.Intn(5)])
		}
		in := b.String()
		require.Equal(t, secretsUngated(in, "[x]"), Secrets(in, "[x]"), "input %q", in)
	}
}

func TestSecrets_GateKeepsPlainTextUntouched(t *testing.T) {
	in := "Plain prose about the build. No credentials, only words and a path /usr/bin/go."
	require.Equal(t, in, Secrets(in, "[x]"))
}

// The same fields through the rule without gates, to see what they save.
func BenchmarkSecretsPerFieldUngated(b *testing.B) {
	s := sample(b)
	var fields []string
	for i := 0; i+4096 <= len(s); i += 4096 {
		fields = append(fields, s[i:i+4096])
	}
	b.SetBytes(int64(len(s)))
	b.ResetTimer()
	for range b.N {
		for _, f := range fields {
			_ = secretsUngated(f, "[redacted]")
		}
	}
}
