package views

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

func TestFromStatusHistory_DurationCalculation(t *testing.T) {
	base := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	history := []model.StatusChange{
		{From: "todo", To: "in_progress", ChangedBy: "user1", ChangedAt: base},
		{From: "in_progress", To: "review", ChangedBy: "user1", ChangedAt: base.Add(2*time.Hour + 15*time.Minute)},
		{From: "review", To: "done", ChangedBy: "user1", ChangedAt: base.Add(26*time.Hour + 30*time.Minute)},
	}

	items := fromStatusHistory(history, Reader{})

	require.Len(t, items, 3)

	// Newest first (AC #2): last transition is at index 0.
	// Third change: review→done — duration from last change to now (dynamic).
	assert.Equal(t, "review", items[0].From)
	assert.Equal(t, "done", items[0].To)
	assert.NotEmpty(t, items[0].Duration)

	// Second change: in_progress→review — 24h15m between transitions.
	assert.Equal(t, "in_progress", items[1].From)
	assert.Equal(t, "review", items[1].To)
	assert.Equal(t, "1d 0h", items[1].Duration)

	// First change: todo→in_progress — 2h15m between transitions.
	assert.Equal(t, "todo", items[2].From)
	assert.Equal(t, "in_progress", items[2].To)
	assert.Equal(t, "2h 15m", items[2].Duration)
}

func TestFromStatusHistory_EmptyHistory(t *testing.T) {
	items := fromStatusHistory(nil, Reader{})
	assert.Nil(t, items)

	items = fromStatusHistory([]model.StatusChange{}, Reader{})
	assert.Nil(t, items)
}

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		name     string
		duration time.Duration
		expected string
	}{
		{"less than a minute", 30 * time.Second, "< 1m"},
		{"minutes only", 45 * time.Minute, "45m"},
		{"hours and minutes", 3*time.Hour + 20*time.Minute, "3h 20m"},
		{"days and hours", 50*time.Hour + 30*time.Minute, "2d 2h"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := FormatDuration(tt.duration)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestHTTPSURL_OnlyHTTPS(t *testing.T) {
	assert.Equal(t, "https://github.com/a/b/issues/1", string(httpsURL("https://github.com/a/b/issues/1")))
	for _, bad := range []string{"javascript:alert(1)", " JavaScript:alert(1)", "data:text/html,x", "http://x.example"} {
		assert.Equal(t, "#", string(httpsURL(bad)), bad)
	}
}

func TestCommentAuthor_NeverRawIDForKnownTypes(t *testing.T) {
	assert.Equal(t, "MCP · Claude Code", Reader{ID: "6b07"}.author(&model.Comment{AuthorID: "6b07", AuthorType: "agent", AuthorName: "MCP · Claude Code"}))
	assert.Equal(t, "you", Reader{ID: "6b07"}.author(&model.Comment{AuthorID: "6b07", AuthorType: "user"}))
	assert.Equal(t, "system", Reader{ID: "u1"}.author(&model.Comment{AuthorType: "system"}))
}

func TestDescHTML_MarkdownSafe(t *testing.T) {
	out := descHTML("- one\n- two\n\n<script>alert(1)</script>")
	assert.Contains(t, out, "<li>one</li>")
	assert.NotContains(t, out, "<script")
}

func TestBuildReports_LatestAndEarlier(t *testing.T) {
	mk := func(s string) *model.Comment {
		return &model.Comment{Type: model.CommentReport, AuthorType: "agent", AuthorName: "bot", Report: &model.Report{State: "working", Summary: s, Commits: []model.CommitRef{{SHA: "0123456789abcdef"}}}}
	}
	d := BuildReports("t1", []*model.Comment{mk("one"), {Type: "note", Body: "x"}, mk("two"), mk("three")}, Reader{})
	require.NotNil(t, d.Latest)
	assert.Equal(t, "three", d.Latest.Summary)
	assert.Equal(t, 3, d.Latest.N)
	assert.Equal(t, "0123456", d.Latest.Commits[0].Short)
	require.Len(t, d.Earlier, 2)
	assert.Equal(t, "two", d.Earlier[0].Summary, "earlier ones newest first")

	assert.Nil(t, BuildReports("t1", nil, Reader{}).Latest)
}
