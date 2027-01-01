package taskkey

import (
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

// (?i) also matches the long s for S and the Kelvin sign for K, which take more bytes.
func TestMask_UnicodeFoldsStayValidText(t *testing.T) {
	for name, c := range map[string]struct{ text, project, keep, want string }{
		"the long s":              {text: "see Aſ-1 now", project: "AS", want: "see Aſ 1 now"},
		"the Kelvin sign":         {text: "O\u212A-1", project: "OK", want: "O\u212A 1"},
		"two in a row":            {text: "ſK-1,sK-2", project: "SK", want: "ſK 1,sK 2"},
		"the kept one stays":      {text: "Aſ-1 AS-2", project: "AS", keep: "AS-1", want: "Aſ-1 AS 2"},
		"plain keys as they were": {text: "demo-5", project: "DEMO", want: "demo 5"},
	} {
		got := Mask(c.text, c.project, c.keep)
		assert.Equal(t, c.want, got, name)
		assert.True(t, utf8.ValidString(got), name)
		if c.keep == "" {
			assert.Empty(t, Find(got, c.project), name)
		}
	}
}
