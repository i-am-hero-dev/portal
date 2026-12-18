package markdown

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderToHTML_TaskKeys(t *testing.T) {
	tests := []struct {
		name, in string
		want     []string
		notWant  []string
	}{
		{"plain", "see BACKSTAGE-6.", []string{`<a href="/t/BACKSTAGE-6" class="t-key-link">BACKSTAGE-6</a>.`}, nil},
		{"in parens", "(→ HERO-12)", []string{`href="/t/HERO-12"`}, nil},
		{"after cyrillic word", "задачаHERO-1", nil, []string{"/t/"}},
		{"glued suffix", "HERO-12a HERO-1-2", nil, []string{"/t/"}},
		{"lowercase", "hero-12", nil, []string{"/t/"}},
		{"leading zero", "HERO-012", nil, []string{"/t/"}},
		{"code span", "`HERO-12`", nil, []string{"/t/"}},
		{"code block", "```\nHERO-12\n```", nil, []string{"/t/"}},
		{"inside link text", "[fix HERO-12](https://x.dev)", []string{`>fix HERO-12</a>`}, []string{"/t/"}},
		{"line start and comma", "HERO-1, HERO-2", []string{`href="/t/HERO-1"`, `, <a href="/t/HERO-2"`}, nil},
		{"linkify still works", "see www.example.com and HERO-4", []string{`href="http://www.example.com"`, `href="/t/HERO-4"`}, nil},
		{"emphasis untouched", "a *b* HERO-5", []string{"<em>b</em>", `href="/t/HERO-5"`}, nil},
		{"one-letter name stays text", "see A-1 and X-1.", nil, []string{"/t/"}},
		{"standards stay text", "UTF-8, SHA-256, ISO-8601, COVID-19 and HTTP-2", nil, []string{"/t/"}},
		{"task next to standards", "UTF-8 is fine, see HERO-12", []string{`href="/t/HERO-12"`}, []string{"/t/UTF"}},
		{"suffixed 12 letters", "see ABCDEFGHIJ12-5 now", []string{`href="/t/ABCDEFGHIJ12-5"`}, nil},
		{"last-resort suffix", "see ABCDEFGHIJX-5 now", []string{`href="/t/ABCDEFGHIJX-5"`}, nil},
		{"too many letters", "ABCDEFGHIJKL-5", nil, []string{"/t/"}},
		{"number too long", "HERO-1234567890", nil, []string{"/t/"}},
		{"in list", "- blocks HERO-3", []string{`href="/t/HERO-3"`}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := RenderToHTML(tt.in)
			require.NoError(t, err)
			for _, w := range tt.want {
				assert.Contains(t, string(out), w)
			}
			for _, w := range tt.notWant {
				assert.NotContains(t, string(out), w)
			}
		})
	}
}
