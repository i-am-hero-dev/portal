package logmask

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSkip_TheRestIsShort(t *testing.T) {
	t.Parallel()
	m := New()
	rest := m.Skip("xx-----BEGIN " + strings.Repeat("A", 5000) + " PRIVATE KEY---")
	assert.LessOrEqual(t, len(rest), 40)
	assert.False(t, m.inKey)
	rest = m.Skip(rest + "--")
	assert.True(t, m.inKey)
	assert.LessOrEqual(t, len(m.Skip(rest+strings.Repeat("x", 5000))), 40)
	assert.True(t, m.inKey, "nothing ended it")
	m.Skip("-----END PRIVATE KEY-----BEGIN PRIVATE KEY-----") // they share the dashes
	assert.True(t, m.inKey)
	m.Skip("-----END " + strings.Repeat("A", 5000) + " PRIVATE KEY-----")
	assert.False(t, m.inKey)
}
