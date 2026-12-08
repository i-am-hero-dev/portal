package web

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	thoughtmodel "iamhero.dev/internal/thought/model"
)

func TestTriageHint(t *testing.T) {
	require.Empty(t, triageHint(nil))
	require.Empty(t, triageHint(&thoughtmodel.Triage{Error: "model: 503", ProjectKey: "X"}), "a failed triage shows nothing")
	require.Equal(t, "→ XFACTORY · research · looks like XFACTORY-4",
		triageHint(&thoughtmodel.Triage{ProjectKey: "XFACTORY", Tags: []string{"research"}, DuplicateOf: "XFACTORY-4"}))
}

func TestApplyTriage_FillsTheForm(t *testing.T) {
	f := ProcessForm{Title: "first line", Projects: []Option{{Value: "p1", Label: "Hero"}, {Value: "p2", Label: "X Factory"}}}
	applyTriage(&f, &thoughtmodel.Triage{ProjectKey: "XFACTORY", Title: "Розібрати акаунт", Tags: []string{"research", "x:growth"}, DuplicateOf: "javascript:alert(1)", Reason: "ріст", Someday: true},
		map[string]string{"HERO": "p1", "XFACTORY": "p2"})
	require.Equal(t, "Розібрати акаунт", f.Title)
	require.False(t, f.Projects[0].Selected)
	require.True(t, f.Projects[1].Selected)
	require.Equal(t, "research, x:growth", f.Tags)
	require.Empty(t, f.DuplicateOf, "not a task key: no link")
	require.True(t, f.Someday)

	g := ProcessForm{Title: "first line"}
	applyTriage(&g, &thoughtmodel.Triage{ProjectKey: "NOPE", Error: "answer: bad"}, nil)
	require.Equal(t, "first line", g.Title, "no useful triage: defaults stay")
}

// Agent- and webhook-written text: the reason is escaped, the link is a /t/ path.
func TestProcessForm_RendersTheSuggestionSafely(t *testing.T) {
	f := ProcessForm{Item: InboxItem{ID: "abc", Content: "x"}, Title: "t", Projects: []Option{{Value: "p2", Label: "X", Selected: true}},
		Tags: "research", DuplicateOf: "XFACTORY-4", Reason: `<img src=x onerror=alert(1)>`}
	var buf bytes.Buffer
	require.NoError(t, ProcessFormTemplate(f).Render(context.Background(), &buf))
	html := buf.String()
	require.Contains(t, html, `<option value="p2" selected>`)
	require.Contains(t, html, `value="research"`)
	require.Contains(t, html, `href="/t/XFACTORY-4"`)
	require.Contains(t, html, `hx-post="/inbox/abc/add-to"`)
	require.Contains(t, html, `{&#34;taskKey&#34;:&#34;XFACTORY-4&#34;}`, "hx-vals built with json.Marshal")
	require.Contains(t, html, "Add to XFACTORY-4")
	require.NotContains(t, html, "<img src=x")

	buf.Reset()
	require.NoError(t, InboxItemRow(InboxItem{ID: "abc", Content: "x", Hint: "→ XFACTORY", Reason: `"><script>alert(1)</script>`}).Render(context.Background(), &buf))
	require.Contains(t, buf.String(), "→ XFACTORY")
	require.NotContains(t, buf.String(), "<script>")
}
