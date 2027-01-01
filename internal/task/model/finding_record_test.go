package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFindingKey(t *testing.T) {
	p := ReviewPoint{Where: "pkg/App.go:13", What: "Lost  write"}
	q := ReviewPoint{Where: "PKG/app.go:90", What: " lost\nWRITE ", Fix: "retry"}
	require.Equal(t, p.FindingKey(), q.FindingKey())
	q.What = "Lost read"
	require.NotEqual(t, p.FindingKey(), q.FindingKey())
	q.What = p.What
	q.Where = "pkg/other.go:13"
	require.NotEqual(t, p.FindingKey(), q.FindingKey())
	q.Where = "no file here"
	p.Where = ""
	require.Equal(t, p.FindingKey(), q.FindingKey())
}

func TestFindingMixedText(t *testing.T) {
	r := Review{FollowUpTask: "A-2", FollowUps: []ReviewPoint{
		{Severity: "should", What: "first", Destination: "A-1"},
		{Severity: "should", What: "second", Destination: "A-2"},
		{Severity: "should", What: "third", CoveredBy: "A-3", Destination: "A-3"},
	}}
	for _, body := range []string{r.Markdown(), r.CommentMarkdown()} {
		require.Contains(t, body, "Follow-ups in A-2")
		require.Contains(t, body, "first (in A-1)\n")
		require.Contains(t, body, "second\n")
		require.Contains(t, body, "third (covered by A-3)\n")
	}
}
