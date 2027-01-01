package views

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

func TestCheckState(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	day := func(d int) *time.Time { at := time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC); return &at }
	for want, task := range map[string]*model.Task{
		"check due 2026-12-20":     {Status: "todo", DueAt: day(20)}, // the whole day counts
		"check overdue 2026-12-19": {Status: "in_progress", DueAt: day(19)},
		"check from 2026-12-25":    {Status: "todo", DeferUntil: day(25)},
		"check open":               {Status: "todo", DeferUntil: day(10)},
		"check someday":            {Status: model.StatusSomeday, DueAt: day(1)},
		"check done 2026-12-18":    {Status: model.StatusDone, DueAt: day(1), CompletedAt: day(18)},
		"check cancelled":          {Status: model.StatusCancelled, DueAt: day(1)},
	} {
		got, class := checkState(task, now)
		assert.Equal(t, want, got)
		assert.NotEmpty(t, class)
	}
}

func TestChecksRow_EscapedAndHiddenWhenEmpty(t *testing.T) {
	render := func(list ...*model.Task) string {
		var b bytes.Buffer
		require.NoError(t, ChecksRow(NewChecksView("t1", list, time.Now())).Render(context.Background(), &b))
		return b.String()
	}
	html := render(&model.Task{Key: "DEMO-2", Title: `<img src=x onerror=alert(1)>`, Status: "todo"})
	assert.Contains(t, html, `href="/t/DEMO-2"`)
	assert.Contains(t, html, "&lt;img")
	assert.NotContains(t, html, "<img")

	empty := render()
	assert.Contains(t, empty, " hidden")
	assert.Contains(t, empty, "gtd-changed from:body", "it appears by itself")
	assert.NotContains(t, empty, "<dialog")
}

// A checks link opens the task; the same kind with anything else is plain text.
func TestLinkPanel_ChecksLink(t *testing.T) {
	var b bytes.Buffer
	d := LinkPanelData{TaskID: "t1", Links: []LinkItem{{Kind: model.LinkChecks, URL: "DEMO-12"}, {Kind: model.LinkChecks, URL: "javascript:alert(1)"}}}
	require.NoError(t, LinkPanel(d).Render(context.Background(), &b))
	assert.Contains(t, b.String(), `href="/t/DEMO-12"`)
	assert.NotContains(t, b.String(), `href="javascript`)
}
