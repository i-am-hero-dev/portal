package views

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

const sourceTaskID = "6b080f2d710000000000e197"

func renderSource(t *testing.T, c templ.Component) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, c.Render(context.Background(), &buf))
	return buf.String()
}

func TestSourcePanel_Row(t *testing.T) {
	at := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	out := renderSource(t, SourcePanel(NewSourceData(taskWith(t, nil, &model.Source{
		Kind: "meeting", Title: "Garden club call", At: &at, Offset: 4395, Quote: "order the seeds in March",
		URL: "https://example.com/rec.mp4",
	}), "alice")))
	assert.Contains(t, out, "MEETING")
	assert.Contains(t, out, "Garden club call")
	assert.Contains(t, out, "2026-11-26")
	assert.Contains(t, out, "«order the seeds in March»")
	assert.Contains(t, out, `href="https://example.com/rec.mp4#t=4395"`)
	assert.Contains(t, out, "01:13:15 · open ↗", "a media file: the link opens it, the player plays")
	assert.Contains(t, out, `aria-label="Recording: Garden club call"`)
	assert.Contains(t, out, `rel="noopener noreferrer"`)
	assert.Contains(t, out, `target="_blank"`)
	assert.Contains(t, out, `hx-boost="false"`)
}

func TestSourcePanel_ObsidianAndYouTube(t *testing.T) {
	out := renderSource(t, SourcePanel(NewSourceData(taskWith(t, nil, &model.Source{
		Title: "t", Offset: 75, URL: "obsidian://open?vault=v&file=m",
	}), "alice")))
	assert.Contains(t, out, `href="obsidian://open?vault=v&amp;file=m"`, "obsidian opens as is")
	assert.NotContains(t, out, `target="_blank"`)
	out = renderSource(t, SourcePanel(NewSourceData(taskWith(t, nil, &model.Source{Title: "t", Offset: 75, URL: "https://youtu.be/abc"}), "alice")))
	assert.Contains(t, out, `href="https://youtu.be/abc?t=75"`)
}

func TestSourcePanel_EmptyIsOneChip(t *testing.T) {
	out := renderSource(t, SourcePanel(NewSourceData(taskWith(t, nil, nil), "alice")))
	assert.Contains(t, out, "+ SOURCE")
	assert.Contains(t, out, `hx-get="/tasks/`+sourceTaskID+`/source"`, "the empty row stays live too")
	assert.Contains(t, out, "task-changed-"+sourceTaskID+" from:body")
	assert.NotContains(t, out, `hx-trigger="task-changed[`, "no hx-trigger filter expression")
	assert.NotContains(t, out, "▶")
}

// A source is written by agents: hostile text must stay text, a hostile URL
// (stored by a path that skipped validation) must not become a live href, in
// the row and in the edit form.
func TestSourcePanel_HostilePayloadsAreInert(t *testing.T) {
	hostile := `<img src=x onerror=alert(1)>`
	for _, u := range []string{"javascript:alert(1)", " JavaScript:alert(1)", "data:text/html,<script>alert(1)</script>"} {
		d := NewSourceData(taskWith(t, nil, &model.Source{
			Kind: "<b>x</b>", Title: hostile, Quote: hostile + "<script>alert(1)</script>", Note: hostile, URL: u, Offset: 60,
		}), "alice")
		for name, out := range map[string]string{"row": renderSource(t, SourcePanel(d)), "form": renderSource(t, SourceForm(d))} {
			assert.NotContains(t, out, "<img", name+" "+u)
			assert.NotContains(t, out, "<script", name+" "+u)
			assert.NotContains(t, out, "<b>x</b>", name+" "+u)
			assert.NotContains(t, out, `href="javascript`, name+" "+u)
			assert.NotContains(t, out, `href=" javascript`, name+" "+u)
			assert.NotContains(t, out, `href="data:`, name+" "+u)
			assert.NotContains(t, out, `href="#"`, name+" "+u)
		}
		assert.Contains(t, renderSource(t, SourcePanel(d)), "&lt;img src=x onerror=alert(1)&gt;")
		assert.NotContains(t, renderSource(t, SourcePanel(d)), "▶", "no play link without a safe URL")
	}
}

func TestSourceForm_Prefilled(t *testing.T) {
	out := renderSource(t, SourceForm(NewSourceData(taskWith(t, nil, &model.Source{Kind: "call", Title: "T", Offset: 795, Quote: "q"}), "alice")))
	assert.Contains(t, out, `value="13:15"`)
	assert.Contains(t, out, "CLEAR")
	assert.NotContains(t, renderSource(t, SourceForm(NewSourceData(taskWith(t, nil, nil), "alice"))), "CLEAR", "nothing to clear")
}

// HERO-123: a vault: source opens through the hub, without an offset.
func TestSourcePanel_VaultOpensThroughTheHub(t *testing.T) {
	out := renderSource(t, SourcePanel(NewSourceData(taskWith(t, nil, &model.Source{Title: "sync", Offset: 1062, URL: "vault:notes/meetings/a b.md"}), "alice")))
	assert.Contains(t, out, `href="/vault/open?task=`+sourceTaskID+`&amp;ref=vault%3Anotes%2Fmeetings%2Fa+b.md"`)
	assert.NotContains(t, out, `href="vault:`)
}
