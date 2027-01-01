package views

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

func renderLinks(t *testing.T, links []model.Link) string {
	t.Helper()
	return renderLinkPanel(t, taskWith(t, links, nil), "alice")
}

func renderLinkPanel(t *testing.T, tk *model.Task, person string) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, LinkPanel(NewLinkPanelData(tk, person)).Render(context.Background(), &buf))
	return buf.String()
}

// Links are written by agents: hostile titles, notes and URLs (stored by a
// path that skipped validation) must not become live markup or a live href.
func TestLinkPanel_HostilePayloadsAreInert(t *testing.T) {
	out := renderLinks(t, []model.Link{
		{Kind: "doc", Title: `<img src=x onerror=alert(1)>`, URL: "javascript:alert(1)", Note: `<script>alert(1)</script>`},
		{Kind: "note", Title: "mixed case", URL: " JavaScript:alert(1)"},
		{Kind: "note", Title: "data", URL: "data:text/html,<script>alert(1)</script>"},
		{Kind: "<b>x</b>", Title: "kind", URL: "https://example.com/ok"},
	})
	assert.NotContains(t, out, "<img")
	assert.NotContains(t, out, "<script")
	assert.NotContains(t, out, "<b>x</b>")
	assert.NotContains(t, out, `href="javascript`)
	assert.NotContains(t, out, `href=" javascript`)
	assert.NotContains(t, out, `href="data:`)
	assert.NotContains(t, out, "href=\"#\"")
	assert.Contains(t, out, "&lt;img src=x onerror=alert(1)&gt;", "the title is shown as text")
	assert.Contains(t, out, `href="https://example.com/ok"`, "the safe link still renders")
}

func TestLinkPanel_ExternalAndObsidianLinks(t *testing.T) {
	out := renderLinks(t, []model.Link{
		{Kind: "pr", Title: "PR", URL: "https://github.com/a/b/pull/1"},
		{Kind: "transcript", URL: "obsidian://open?vault=v&file=meetings%2Fstandup"},
	})
	assert.Contains(t, out, `target="_blank" rel="noopener noreferrer" hx-boost="false"`)
	assert.Contains(t, out, `href="obsidian://open?vault=v&amp;file=meetings%2Fstandup"`)
	assert.Contains(t, out, ">meetings/standup<", "without a title the vault file is the label")
	assert.Equal(t, 1, bytes.Count([]byte(out), []byte(`target="_blank"`)), "obsidian links open without a new tab")
}

func TestLinkPanel_EmptyIsOnlyTheHeader(t *testing.T) {
	out := renderLinks(t, nil)
	assert.Contains(t, out, "+ LINK")
	assert.NotContains(t, out, `<ul class="t-links"`)
	assert.NotContains(t, out, "no links")
}

func TestLinkLabel(t *testing.T) {
	assert.Equal(t, "github.com/a/b/pull/1", linkLabel(LinkItem{URL: "https://github.com/a/b/pull/1/"}))
	assert.Equal(t, "Title", linkLabel(LinkItem{Title: "Title", URL: "https://x.y"}))
}

// The "≡ N tasks" action appears only when another task shares the link, and
// the key reaches the URL percent-encoded.
func TestLinkPanel_SharedAction(t *testing.T) {
	key := "obsidian://open?file=meetings%2Fa+b&vault=v"
	links := []model.Link{
		{Kind: "transcript", Title: `<img src=x onerror=alert(1)>`, URL: "obsidian://open?vault=v&file=meetings%2Fa+b", Key: key},
		{Kind: "pr", Title: "alone", URL: "https://github.com/a/b/pull/1", Key: "https://github.com/a/b/pull/1"},
	}
	d := NewLinkPanelData(taskWith(t, links, nil), "alice")
	assert.Equal(t, []string{key, "https://github.com/a/b/pull/1"}, d.LinkKeys())
	d = d.WithShared(map[string]int{key: 2, "https://github.com/a/b/pull/1": 1})
	var buf bytes.Buffer
	require.NoError(t, LinkPanel(d).Render(context.Background(), &buf))
	out := buf.String()
	assert.Equal(t, 1, strings.Count(out, "t-link-shared"), "only the shared link has the action")
	assert.Contains(t, out, "≡ 2 tasks")
	assert.Contains(t, out, `href="/all?link=obsidian%3A%2F%2Fopen%3Ffile%3Dmeetings%252Fa%2Bb%26vault%3Dv"`)
	assert.NotContains(t, out, "<img", "the hostile title stays text")
}

// HERO-122: a vault: link opens through the hub, which signs a short link;
// the raw vault: text is never an href.
func TestLinkPanel_VaultLinkOpensThroughTheHub(t *testing.T) {
	out := renderLinks(t, []model.Link{{Kind: "note", URL: "vault:notes/проєкти/a b.md"}})
	assert.Contains(t, out, `href="/vault/open?task=6b080f2d710000000000e197&amp;ref=vault%3Anotes%2F`)
	assert.NotContains(t, out, `href="vault:`)
	assert.Contains(t, out, ">проєкти/a b.md<", "the path is the label")
	assert.Contains(t, out, `target="_blank"`)
}

// HERO-274 review: an agent-added vault link (any case of the scheme) shows
// PENDING and a Confirm form that posts itself; its hostile title stays text.
func TestLinkPanel_PendingVaultLinkHasConfirm(t *testing.T) {
	out := renderLinks(t, []model.Link{
		{Kind: "note", Title: `<img src=x onerror=alert(1)>`, URL: "VAULT:notes/a.md", ByAgent: true},
		{Kind: "note", Title: "owner's", URL: "vault:notes/b.md"},
		{Kind: "doc", Title: "web", URL: "https://example.com", ByAgent: true},
	})
	assert.Equal(t, 1, strings.Count(out, ">PENDING<"), "only the agent-added vault link")
	assert.Contains(t, out, `hx-post="/tasks/6b080f2d710000000000e197/links/0/confirm"`)
	assert.Contains(t, out, `hx-disabled-elt="find button"`)
	assert.NotContains(t, out, "<img src=x")
	assert.Contains(t, out, `name="url" value="VAULT:notes/a.md"`)
}

// The Links panel refreshes itself: it re-fetches on the task's push and on
// the freshness dot, holds the push while its add form is being used, and
// has its help sheet. The add form stays hidden until "+ LINK" is pressed.
func TestLinkPanel_LivePanelWithDotAndHelp(t *testing.T) {
	out := renderLinks(t, nil)
	id := "6b080f2d710000000000e197"
	assert.Contains(t, out, `hx-get="/tasks/`+id+`/links"`)
	assert.Contains(t, out, "task-changed-"+id+" from:body")
	assert.Contains(t, out, "fresh-refresh")
	assert.Contains(t, out, `data-skip-while="task-panel-links task-changed|busy|#task-links"`)
	assert.Contains(t, out, `data-fresh-target="#task-links"`)
	assert.Contains(t, out, `data-dialog-open="help-links"`)
	assert.Contains(t, out, `<div id="link-add" hidden>`)
}
