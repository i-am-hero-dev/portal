package page

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheck(t *testing.T) {
	big := []byte(strings.Repeat("a", MaxSize+1))
	tests := []struct {
		name string
		file string
		data []byte
		want error
	}{
		{"html", "page.html", []byte("<html></html>"), nil},
		{"htm upper case", "PAGE.HTM", []byte("<p>x</p>"), nil},
		{"script payload is not inspected", "p.html", []byte(`<script>alert(1)</script>`), nil},
		{"exactly at the limit", "p.html", []byte(strings.Repeat("a", MaxSize)), nil},
		{"over the limit", "p.html", big, ErrTooBig},
		{"empty", "p.html", nil, ErrEmpty},
		{"svg", "p.svg", []byte("<svg/>"), ErrType},
		{"no extension", "page", []byte("<p>"), ErrType},
		{"png renamed", "p.html", []byte("\x89PNG\r\n\x1a\n\xff\xfe"), ErrType},
		{"nul byte", "p.html", []byte("<p>\x00</p>"), ErrType},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.ErrorIs(t, check(tt.file, tt.data), tt.want)
		})
	}
}

func TestCleanTitle(t *testing.T) {
	assert.Equal(t, "fallback.html", cleanTitle("   ", "fallback.html"))
	assert.Equal(t, "ab", cleanTitle("a\x00\nb", "x"))
	assert.Len(t, []rune(cleanTitle(strings.Repeat("я", 500), "x")), MaxTitle)
}

func TestNewSlug(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 2000; i++ {
		s := newSlug()
		require.True(t, validSlug(s), s)
		require.False(t, seen[s], "no repeats")
		seen[s] = true
	}
	assert.False(t, validSlug("short"))
	assert.False(t, validSlug(strings.Repeat("-", slugLen)))
	assert.False(t, validSlug(strings.Repeat("a", slugLen)+"/"))
}
