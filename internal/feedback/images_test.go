package feedback

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCleanPage(t *testing.T) {
	for in, want := range map[string]string{
		"/tasks/abc": "/tasks/abc", "https://evil.test": "", "//evil.test": "", "javascript:alert(1)": "",
		"/a\nb": "", "": "",
	} {
		assert.Equal(t, want, cleanPage(in), in)
	}
}

func TestSplitText(t *testing.T) {
	title, body := splitText("  Inbox edit\nmore words\n")
	assert.Equal(t, "Inbox edit", title)
	assert.Equal(t, "more words", body)
	long := string(bytes.Repeat([]byte("a"), 300))
	title, body = splitText(long)
	assert.Len(t, []rune(title), 200)
	assert.Equal(t, long, body)
}
