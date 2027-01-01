package views

import (
	"context"
	"strings"
	"testing"

	"github.com/a-h/templ"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/tasktier"
)

func rendered(t *testing.T, c templ.Component) string {
	t.Helper()
	var b strings.Builder
	require.NoError(t, c.Render(context.Background(), &b))
	return b.String()
}

// The mark says why the gates wait, so it is shown only where they do.
func TestNewPushNotRead_ShownOnTheTask(t *testing.T) {
	v := &TaskBlockView{TaskID: "t1", View: tasktier.TaskView{Behind: true, Gates: true, Effective: tasktier.Effective{Applies: true}}}
	assert.Contains(t, rendered(t, effectiveChips(v)), "TIER FILE NOT RE-READ")
	assert.Contains(t, rendered(t, TaskBlock(v)), "if GitHub cannot be read, the wait goes on", "a phone has no hover title")
	v.View.Behind = false
	assert.NotContains(t, rendered(t, effectiveChips(v)), "TIER FILE NOT RE-READ")
}

// The project page says it in visible text too, and only while the gates wait.
func TestNewPushNotRead_ExplainedOnTheProject(t *testing.T) {
	const note = "Until that file is read, auto-merge waits and agents cannot close tasks; you can."
	const chip = ">TIER FILE NOT RE-READ</span>" // the help names it too
	block := func(a tasktier.Active) string {
		return rendered(t, Block(BlockView{ProjectID: "p1", Active: &a}))
	}
	waiting := block(tasktier.Active{Behind: true, Gates: true})
	assert.Contains(t, waiting, chip)
	assert.Contains(t, waiting, note)
	for name, a := range map[string]tasktier.Active{
		"gates off":   {Behind: true},
		"nothing new": {Gates: true},
		"being read":  {Behind: true, Gates: true, Reading: true},
	} {
		html := block(a)
		assert.NotContains(t, html, chip, name)
		assert.NotContains(t, html, note, name)
	}
}
