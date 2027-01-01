package page

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCheckAnswer(t *testing.T) {
	tests := []struct {
		name, field, value string
		want               error
	}{
		{"plain", "line-01", "ok", nil},
		{"empty value clears a field", "line-01", "", nil},
		{"all the id symbols", "q.3:a_b-c", "x", nil},
		{"value at the cap", "f", strings.Repeat("a", MaxValueBytes), nil},
		{"value over the cap", "f", strings.Repeat("a", MaxValueBytes+1), ErrValue},
		{"multibyte value counted in bytes", "f", strings.Repeat("я", MaxValueBytes/2+1), ErrValue},
		{"invalid utf-8", "f", "\xff\xfe", ErrValue},
		{"empty id", "", "x", ErrField},
		{"id starts with a symbol", "-a", "x", ErrField},
		{"id with a space", "a b", "x", ErrField},
		{"id with a slash", "a/b", "x", ErrField},
		{"id with a dollar (mongo operator)", "$set", "x", ErrField},
		{"id too long", strings.Repeat("a", 65), "x", ErrField},
		{"id at the limit", strings.Repeat("a", 64), "x", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.ErrorIs(t, checkAnswer(tt.field, tt.value), tt.want)
		})
	}
}
