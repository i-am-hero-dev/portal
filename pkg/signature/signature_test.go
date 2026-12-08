package signature

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSignAndValid(t *testing.T) {
	body := []byte(`{"zen":"x"}`)
	// Known vector: printf '{"zen":"x"}' | openssl dgst -sha256 -hmac s
	sig := Sign([]byte("s"), body)
	assert.Equal(t, "sha256=9878169e43208bcba08136043ad0a41a699a1972373c87c43293c8ced7aeca02", sig)
	assert.True(t, Valid([]byte("s"), body, sig))
	assert.False(t, Valid([]byte("other"), body, sig))
	assert.False(t, Valid(nil, body, Sign(nil, body)), "empty secret never validates")
	assert.False(t, Valid([]byte("s"), body, ""))
	assert.False(t, Valid([]byte("s"), body, "sha1=abc"))
}
