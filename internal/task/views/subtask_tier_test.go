package views_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/views"
	"iamhero.dev/internal/tasktier"
)

func TestClaimShort(t *testing.T) {
	for in, want := range map[string]string{
		"claude hook · key a1b2c3 · session 1000-2000": "claude hook",
		"claude":      "claude",
		"alice · web": "alice",
		"":            "",
	} {
		assert.Equal(t, want, views.ClaimShort(in), in)
	}
}

func TestTierMarkOf(t *testing.T) {
	set := tasktier.Builtin()
	name := set.Names()[0]
	pending := tasktier.Values{Predicted: name}
	m := views.TierMarkOf(&tasktier.TaskView{Values: pending, Effective: tasktier.Resolve(&pending, set, true)})
	require.NotNil(t, m)
	assert.Equal(t, name, m.Names)
	assert.Equal(t, "DIFF NOT READ YET", m.State)

	done := tasktier.Values{Predicted: name, Actual: tasktier.Actual{State: tasktier.StateComplete}}
	m = views.TierMarkOf(&tasktier.TaskView{Values: done, Effective: tasktier.Resolve(&done, set, true)})
	require.NotNil(t, m)
	assert.Empty(t, m.State, "a trusted tier shows no state chip")

	assert.Nil(t, views.TierMarkOf(&tasktier.TaskView{Effective: tasktier.Resolve(nil, set, false)}), "no repo and no values: no chip")
}

// The claim chip shows the short agent name; the full name stays in the title
// and for screen readers. The tier chip sits in the same cell as the status.
func TestSubtaskRow_ShortClaimAndTierChip(t *testing.T) {
	full := "claude hook · key a1b2c3 · session 1000-2000"
	items := []views.TaskItem{{ID: "a", Key: "DEMO-1", Title: "one", Status: "todo", ClaimedBy: full, ClaimIsAgent: true,
		Tier: &views.TierMark{Names: "addition", State: "DIFF NOT READ YET", StateTitle: "why"}}}
	var buf bytes.Buffer
	require.NoError(t, views.SubtaskList("p", items).Render(context.Background(), &buf))
	out := buf.String()
	assert.Contains(t, out, `title="Claimed by `+full+`"`)
	assert.Contains(t, out, `aria-hidden="true">claude hook</span>`)
	assert.Contains(t, out, ">addition</b>")
	assert.Contains(t, out, "DIFF NOT READ YET")
	assert.Contains(t, out, `class="t-sub-r"`)
}

// A tier chip changes when the waiter read the project's tier file; a list with
// no chip does not listen for that.
func TestSubtaskSection_HearsTheTierFile(t *testing.T) {
	html := func(m *views.TierMark) string {
		var buf bytes.Buffer
		items := []views.TaskItem{{ID: "a", ProjectID: "p1", Key: "DEMO-1", Tier: m}, {ID: "b", ProjectID: "p1", Key: "DEMO-2", Tier: m}}
		require.NoError(t, views.SubtaskSection("p", items).Render(context.Background(), &buf))
		return buf.String()
	}
	assert.Equal(t, 1, strings.Count(html(&views.TierMark{State: "READING…"}), "tiers-changed-p1 from:body, tiers-changed from:body"))
	assert.NotContains(t, html(nil), "tiers-changed-p1")
}
