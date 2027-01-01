package logmask

import (
	"os"
	"strings"
	"testing"
)

// sample is about 1 MB of this package's own sources, which name tokens and
// keys in nearly every line: the worst case for a pre-check that looks for
// such words, so the benchmark shows the least the gates save.
func sample(tb testing.TB) string {
	tb.Helper()
	var b strings.Builder
	for _, f := range []string{"logmask.go", "secrets.go", "gate.go", "logmask_test.go"} {
		d, err := os.ReadFile(f)
		if err != nil {
			tb.Fatal(err)
		}
		b.WriteString(string(d))
	}
	s := b.String()
	for len(s) < 1<<20 {
		s += s
	}
	return s[:1<<20]
}

func BenchmarkSecrets1MB(b *testing.B) {
	s := sample(b)
	b.SetBytes(int64(len(s)))
	b.ResetTimer()
	for range b.N {
		_ = Secrets(s, "[redacted]")
	}
}

// BenchmarkSecretsPerField is how the hub calls Secrets: once per prompt,
// answer or tool parameter, here 4 KB each, over text that mentions tokens
// and keys far more often than a normal conversation does.
func BenchmarkSecretsPerField(b *testing.B) {
	s := sample(b)
	var fields []string
	for i := 0; i+4096 <= len(s); i += 4096 {
		fields = append(fields, s[i:i+4096])
	}
	b.SetBytes(int64(len(s)))
	b.ResetTimer()
	for range b.N {
		for _, f := range fields {
			_ = Secrets(f, "[redacted]")
		}
	}
}
