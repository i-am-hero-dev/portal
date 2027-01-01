package views

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
)

func TestSourceMedia_Kinds(t *testing.T) {
	cases := map[string]string{
		"https://example.com/rec.mp3":           "audio",
		"https://example.com/a/rec.M4A?sig=1#x": "audio",
		"https://example.com/rec.webm":          "video",
		"vault:notes/meetings/2026-11-26.m4a":   "audio",
		"vault:notes/meetings/2026-11-26.md":    "",
		"https://youtu.be/abc":                  "",
		"http://example.com/rec.mp3":            "",
		"javascript:alert(1)//x.mp3":            "",
		"obsidian://open?vault=v&file=rec.mp3":  "",
	}
	for in, want := range cases {
		assert.Equal(t, want, sourceMedia(in), in)
	}
}

func TestSourcePanel_InlinePlayerAtOffset(t *testing.T) {
	out := renderSource(t, SourcePanel(NewSourceData(taskWith(t, nil, &model.Source{Title: "t", Offset: 75, URL: "https://example.com/rec.mp3"}), "alice")))
	assert.Contains(t, out, `<audio class="t-src-media" controls preload="none"`)
	assert.Contains(t, out, `src="https://example.com/rec.mp3#t=75"`)

	out = renderSource(t, SourcePanel(NewSourceData(taskWith(t, nil, &model.Source{Title: "t", Offset: 75, URL: "vault:notes/rec/2026-11-26.m4a"}), "alice")))
	assert.Contains(t, out, "<audio")
	assert.Contains(t, out, `src="/vault/open?task=`+sourceTaskID+`&amp;ref=vault%3Anotes%2Frec%2F2026-11-26.m4a#t=75"`)

	out = renderSource(t, SourcePanel(NewSourceData(taskWith(t, nil, &model.Source{Title: "t", URL: "https://youtu.be/abc"}), "alice")))
	assert.NotContains(t, out, "<audio")
	assert.NotContains(t, out, "<video")
}
