package views

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// HERO-320: an agent moved DEMO-2 to review over MCP and the open page kept
// showing todo. The head now re-fetches itself on the task's push event,
// and not while one of its inline editors is open.
func TestTaskHead_RefreshesOnItsTaskPush(t *testing.T) {
	const id = "65f1a2b3c4d5e6f708192a3b"
	var b bytes.Buffer
	require.NoError(t, TaskHead(TaskItem{ID: id, Key: "DEMO-2", Title: "x", Status: "review", CreatedAt: time.Now(), UpdatedAt: time.Now()}).Render(context.Background(), &b))
	html := b.String()
	assert.Contains(t, html, `id="task-head"`)
	assert.Contains(t, html, `hx-get="/tasks/`+id+`/head"`)
	assert.Contains(t, html, "task-changed-"+id+" from:body")
	assert.Contains(t, html, `data-skip-while="task-panel-head task-panel-description task-panel-dependency task-changed|any|#task-head form, #task-head dialog[open], #task-head :focus:not([id])"`)
	assert.Contains(t, html, `id="task-status"`, "the status sits inside the refreshed part")
}

func TestHeadTriggers_RecoveryAndOfflinePoll(t *testing.T) {
	tr := HeadTriggers("abc")
	assert.Contains(t, tr, "task-changed-abc from:body")
	assert.Contains(t, tr, "task-changed from:body", "one refresh after the stream comes back")
	assert.Contains(t, tr, "poll-offline-5m from:body")
	assert.NotContains(t, tr, "[", "no hx-trigger filter: htmx would eval it")
	assert.Equal(t, "task-panel-head task-panel-description task-panel-dependency task-changed|any|form#task-desc", HeadSkip("form#task-desc"))
}

// HERO-320 review: the refreshed head carries the delivery line itself. A
// lazy slot inside the swapped head either jumped (re-fetched on every
// push) or, preserved, kept showing an old PR state.
func TestTaskHeadLive_RendersDeliveryInline(t *testing.T) {
	const id = "65f1a2b3c4d5e6f708192a3b"
	item := TaskItem{ID: id, Key: "X-1", Title: "x", Status: "review", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	var lazy, live, none bytes.Buffer
	require.NoError(t, TaskHead(item).Render(context.Background(), &lazy))
	require.NoError(t, TaskHeadLive(item, &DeliveryView{Label: "merged"}).Render(context.Background(), &live))
	require.NoError(t, TaskHeadLive(item, nil).Render(context.Background(), &none))
	assert.Contains(t, lazy.String(), `<div id="task-delivery" data-part-empty hx-get="/tasks/`+id+`/delivery" hx-trigger="task-panel-delivery-`, "an empty place, filled with the details group or by a push")
	assert.NotContains(t, live.String(), `hx-trigger="load`, "no lazy fetch in the refresh")
	assert.Contains(t, live.String(), "merged")
	assert.Contains(t, none.String(), `id="task-delivery"`, "the wrapper stays so the line can appear later")
	assert.NotContains(t, none.String(), `t-kv-l">delivery`, "no record, no line")
}
