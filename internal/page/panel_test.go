package page

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/billing/model"
)

// hostile is text an agent controls (title, author name): it must come out
// of every hub view as text, never as live markup.
const hostile = `<img src=x onerror=alert(1)><script>alert(1)</script>"><b onmouseover=alert(1)>`

func assertNoLiveMarkup(t *testing.T, html string) {
	t.Helper()
	for _, bad := range []string{"<img src=x", "<script>alert", "<b onmouseover", `"><b`} {
		assert.NotContains(t, html, bad)
	}
}

func TestPanel_EscapesAgentText(t *testing.T) {
	var buf bytes.Buffer
	v := PanelView{TaskID: "6b226bd92d00000000001681", Items: []PanelItem{{
		ID: "6b226bd92d00000000001682", Title: hostile, Author: hostile, Size: "1 KB",
		PublicURL: "https://iamhero.page/q/AbCdEfGhIjKlMnOpQrStUv",
	}}}
	require.NoError(t, Panel(v).Render(context.Background(), &buf))
	assertNoLiveMarkup(t, buf.String())
	assert.Contains(t, buf.String(), "&lt;img src=x")
}

func TestPanel_NoLinkForNonHTTPURL(t *testing.T) {
	var buf bytes.Buffer
	v := PanelView{TaskID: "t", Items: []PanelItem{{ID: "p", Title: "x", PublicURL: "javascript:alert(1)"}}}
	require.NoError(t, Panel(v).Render(context.Background(), &buf))
	assert.NotContains(t, buf.String(), "javascript:")
	assert.NotContains(t, buf.String(), `target="_blank"`, "a bad address gets no open link")
}

func TestPanel_EmptyShowsNothingButTheAnchor(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, Panel(PanelView{TaskID: "t"}).Render(context.Background(), &buf))
	out := buf.String()
	assert.Contains(t, out, `id="task-pages"`)
	assert.NotContains(t, out, "<section")
}

func TestFrame_IsSandboxedWithoutSameOrigin(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, Frame("https://iamhero.page/q/AbCdEfGhIjKlMnOpQrStUv", hostile, "p1", hostile, 1).Render(context.Background(), &buf))
	out := buf.String()
	assertNoLiveMarkup(t, out)
	assert.Contains(t, out, `sandbox="allow-scripts allow-popups"`)
	assert.NotContains(t, out, "allow-same-origin")
	assert.Contains(t, out, `referrerpolicy="no-referrer"`)
}

func TestWrapper_EscapesTitle(t *testing.T) {
	var buf bytes.Buffer
	v := WrapperView{Title: hostile, FramePath: "/q/x"}
	require.NoError(t, Wrapper(v).Render(context.Background(), &buf))
	assertNoLiveMarkup(t, buf.String())
}

func TestPanel_ShowsStorageUsage(t *testing.T) {
	var buf bytes.Buffer
	v := PanelView{TaskID: "t", Usage: storageLine(12, 500), UsageShort: storageShort(12, 500), Items: []PanelItem{{ID: "p", Title: "x"}}}
	require.NoError(t, Panel(v).Render(context.Background(), &buf))
	assert.Contains(t, buf.String(), "12 of 500 MB used by files and pages")
	assert.Contains(t, buf.String(), "12 / 500 MB")
	assert.Equal(t, "7 MB used by files and pages", storageLine(7, model.Unlimited))
}

// A page the operator switched off is marked in the owner's list, in the task
// panel and in the public pages list.
func TestPanels_MarkDisabledPages(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, Panel(PanelView{TaskID: "t", Items: []PanelItem{{ID: "p", Title: "x", Disabled: true}, {ID: "q", Title: "y"}}}).Render(context.Background(), &buf))
	assert.Equal(t, 1, strings.Count(buf.String(), `t-s-red" title="Switched off`))
	buf.Reset()
	require.NoError(t, PublicList(PublicView{Items: []PublicItem{{ID: "p", Title: "x", Disabled: true}}}).Render(context.Background(), &buf))
	assert.Contains(t, buf.String(), `t-s-red" title="Switched off`)
}
