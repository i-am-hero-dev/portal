package views

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestBuildActivity_MergesNewestFirst(t *testing.T) {
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	task := &model.Task{
		CreatedAt:     t0,
		StatusHistory: []model.StatusChange{{From: "todo", To: "in_progress", ChangedAt: t0.Add(time.Hour)}},
		References:    []model.Reference{{URL: "https://github.com/a/b/issues/1", SourceType: "github-issue", ExtractedKey: "a/b#1", AddedAt: t0.Add(2 * time.Hour)}},
	}
	comments := []*model.Comment{{AuthorID: "x", AuthorName: "claude", AuthorType: "agent", Body: "plan\nsecond line", CreatedAt: t0.Add(3 * time.Hour)}}

	ev := BuildActivity(task, comments, Reader{})

	require.Len(t, ev, 4)
	assert.Equal(t, "commented: plan", ev[0].Text, "newest first, first line only")
	assert.True(t, ev[0].Agent)
	assert.Equal(t, "claude", ev[0].Source)
	assert.Equal(t, "github-issue a/b#1", ev[1].Text)
	assert.Equal(t, "todo → in progress", ev[2].Text)
	assert.Equal(t, "created", ev[3].Text)
}

// A user comment reads "you", as in the comment list, never the raw id.
func TestBuildActivity_UserCommentSaysYou(t *testing.T) {
	c := &model.Comment{AuthorID: "69a7499e", AuthorType: "user", Body: "hi", CreatedAt: utc.Now()}
	ev := BuildActivity(&model.Task{CreatedAt: c.CreatedAt.Add(-time.Hour)}, []*model.Comment{c}, Reader{ID: "69a7499e"})
	require.NotEmpty(t, ev)
	assert.Equal(t, "you", ev[0].Source)
}

func TestBuildAgent_ClaimAndHeartbeat(t *testing.T) {
	now := time.Date(2026, 11, 25, 14, 41, 0, 0, time.UTC)
	task := &model.Task{Claim: &model.Claim{
		ActorID: "tok1", ActorType: "agent", ActorName: "claude",
		ClaimedAt: now.Add(-22 * time.Minute), ExpiresAt: now.Add(8 * time.Minute),
		Beats: []time.Time{now.Add(-22 * time.Minute), now.Add(-1 * time.Minute), now.Add(-3 * time.Hour)},
	}}
	comments := []*model.Comment{
		{AuthorType: "agent", Type: model.CommentProgress, Body: "step 2", CreatedAt: now.Add(-time.Minute)},
		{AuthorType: "user", Type: model.CommentNote, Body: "hi", CreatedAt: now},
	}

	p := BuildAgent(task, comments, now, Reader{})

	assert.True(t, p.Active)
	assert.Equal(t, "claude", p.Who)
	assert.True(t, p.IsAgent)
	assert.Equal(t, "14:49 · 8m left", p.Expires)
	assert.Equal(t, 2, countTrue(p.Slots), "the 3h-old beat is outside the 2h strip")
	assert.True(t, p.Slots[len(p.Slots)-1], "the last beat lands in the newest slot")
	require.Len(t, p.Notes, 1, "only agent progress/blocker notes")
}

func TestBuildAgent_NoClaim(t *testing.T) {
	p := BuildAgent(&model.Task{}, nil, utc.Now(), Reader{})
	assert.False(t, p.Claimed)
}

func TestBuildActivity_TagChanges(t *testing.T) {
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	task := &model.Task{CreatedAt: t0, TagHistory: []model.TagChange{
		{Key: "client", Value: "acme", By: "work agent", At: t0.Add(time.Minute)},
		{Key: "home", Removed: true, By: "you", At: t0.Add(2 * time.Minute)},
	}}
	ev := BuildActivity(task, nil, Reader{})
	require.Len(t, ev, 3)
	assert.Equal(t, "untagged home", ev[0].Text)
	assert.False(t, ev[0].Agent)
	assert.Equal(t, "tagged client:acme", ev[1].Text)
	assert.Equal(t, "work agent", ev[1].Source)
	assert.True(t, ev[1].Agent)
}

func TestBuildActivity_LinkChanges(t *testing.T) {
	t0 := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	task := &model.Task{CreatedAt: t0, LinkHistory: []model.LinkChange{
		{Label: "Standup", By: "work agent", At: t0.Add(time.Minute)},
		{Label: "github.com", Removed: true, By: "you", At: t0.Add(2 * time.Minute)},
	}}
	ev := BuildActivity(task, nil, Reader{})
	require.Len(t, ev, 3)
	assert.Equal(t, "removed link github.com", ev[0].Text)
	assert.False(t, ev[0].Agent)
	assert.Equal(t, "added link Standup", ev[1].Text)
	assert.Equal(t, "work agent", ev[1].Source)
	assert.True(t, ev[1].Agent)
}

// Link titles are written by agents: the Activity tab must show them as text.
func TestActivityLog_HostileLinkLabelIsInert(t *testing.T) {
	task := &model.Task{CreatedAt: utc.Now(), LinkHistory: []model.LinkChange{
		{Label: `<img src=x onerror=alert(1)>`, By: `<script>alert(1)</script>`, At: utc.Now()},
	}}
	var buf bytes.Buffer
	d := SheetData{TaskID: "6b080f2d710000000000e197", Tab: "activity", Events: BuildActivity(task, nil, Reader{})}
	require.NoError(t, ActivityLog(d).Render(context.Background(), &buf))
	out := buf.String()
	assert.NotContains(t, out, "<img")
	assert.NotContains(t, out, "<script")
	assert.Contains(t, out, "added link &lt;img src=x onerror=alert(1)&gt;")
}

func TestBuildActivity_NamesStatusAndClaimActors(t *testing.T) {
	at := utc.Now()
	tk := &model.Task{
		StatusHistory: []model.StatusChange{{From: "todo", To: "in_progress", ActorType: "agent", ActorName: "acme-bot", ChangedAt: at}},
		ClaimLog:      []model.ClaimEvent{{Action: model.ClaimActionReleased, ByType: "user", Holder: "acme-bot", At: at.Add(time.Second)}},
	}
	ev := BuildActivity(tk, nil, Reader{})
	require.Len(t, ev, 3)
	assert.Equal(t, "you", ev[0].Source)
	assert.Equal(t, "released the claim of acme-bot", ev[0].Text)
	assert.Equal(t, "acme-bot", ev[1].Source)
	assert.True(t, ev[1].Agent)
}
