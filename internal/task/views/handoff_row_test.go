package views

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func headHTML(t *testing.T, m *model.Task) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, TaskHead(FromModel(m)).Render(context.Background(), &b))
	return b.String()
}

func TestTaskHead_ShowsWaitingAssignmentAndReview(t *testing.T) {
	now := utc.Now()
	m := &model.Task{
		Key: "DEMO-1", Title: "x", Status: "review", CreatedAt: now, UpdatedAt: now,
		Assignment: &model.Assignment{SessionID: "s-1", SessionName: "<b>alice</b>", AssignedAt: now, ExpiresAt: now.Add(time.Hour)},
		ReviewHold: &model.ReviewHold{SHA: "a1b2c3d40011", Reviewer: "Opus", StartedAt: now, ExpiresAt: now.Add(10 * time.Minute)},
	}
	html := headHTML(t, m)
	assert.Contains(t, html, "handed to")
	assert.Contains(t, html, "&lt;b&gt;alice&lt;/b&gt;", "a session's name is text")
	assert.Contains(t, html, "waiting for it to claim the task")
	assert.Contains(t, html, "Opus")
	assert.Contains(t, html, "reviewing commit a1b2c3d4")

	assert.Regexp(t, `load delay:(600|601|599)s`, html, "one refresh when the first row times out")

	back := bson.NewObjectID()
	m.Assignment.Settle = &back
	html = headHTML(t, m)
	assert.Contains(t, html, "waiting for it to settle the text a review sent back")
	assert.NotContains(t, html, "waiting for it to claim the task")

	m.Assignment.ExpiresAt, m.ReviewHold.ExpiresAt = now, now
	html = headHTML(t, m)
	assert.NotContains(t, html, "handed to", "an expired assignment is not shown")
	assert.NotContains(t, html, "reviewing commit", "an expired review is not shown")
	assert.NotContains(t, html, "load delay", "no row, no timer")
}

func TestTaskHead_OnHoldTheStatusIsHold(t *testing.T) {
	const evil = `<img src=x onerror=alert(1)>`
	now := utc.Now()
	until := time.Date(2099, 1, 2, 0, 0, 0, 0, time.UTC)
	other := bson.NewObjectID()
	m := &model.Task{Key: "DEMO-1", Title: "x", Status: "hold", HeldFrom: "review", CreatedAt: now, UpdatedAt: now, HeldBy: &model.HeldReason{Kind: model.HeldTask, TaskID: other}}
	item := FromModel(m)
	item.Hold = []model.HeldReason{{Kind: model.HeldWindow, Text: evil, Until: &until}}
	var b bytes.Buffer
	require.NoError(t, TaskHead(item).Render(context.Background(), &b))
	html := b.String()
	statusOf := func(html string) string {
		return html[strings.Index(html, `id="task-status"`):strings.Index(html, ">type<")]
	}
	status := statusOf(html)
	assert.Regexp(t, `</span>\s*hold\s*</span>`, status)
	assert.Contains(t, status, "until 2099-01-02 00:00 UTC")
	assert.Contains(t, status, "then back to review")
	assert.NotContains(t, html, "<img")
	assert.Contains(t, html, "task-panel-dependency-"+other.Hex(), "the open page follows the task it waits for")
	assert.Contains(t, html, "load delay:86401s", "a far end is asked for once a day: a longer timer would fire at once")
	soon := now.Add(10 * time.Minute)
	item.Hold[0].Until = &soon
	assert.Regexp(t, `load delay:(599|600|601)s`, PeekTriggers(&item))
	assert.Regexp(t, `load delay:(599|600|601)s`, subtaskTriggers("x", []TaskItem{item}))
	m.EndHold()
	assert.NotContains(t, statusOf(headHTML(t, m)), "hold", "nothing holds it")
}
