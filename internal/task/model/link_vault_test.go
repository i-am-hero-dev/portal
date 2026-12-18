package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseLinkURL_VaultRefs(t *testing.T) {
	for _, ok := range []string{"vault:notes/a.md", "vault:notes/проєкти/my note.md"} {
		assert.True(t, SafeLinkURL(ok), ok)
		assert.Equal(t, ok, LinkKey(ok))
	}
	for _, bad := range []string{"vault:notes/../x", "vault:notes/.env", "vault:/etc/passwd", "vault:big comp/a", "vault:x"} {
		assert.False(t, SafeLinkURL(bad), bad)
	}
}
