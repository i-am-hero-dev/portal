package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCleanTitle_ControlCharsBecomeSpaces(t *testing.T) {
	assert.Equal(t, "a  Bcc: x@evil.test", cleanTitle("a\r\nBcc: x@evil.test"))
	assert.Equal(t, "plain title", cleanTitle("  plain title \n"))
	assert.Equal(t, "a b", cleanTitle("a\x00b"))
}
