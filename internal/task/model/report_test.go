package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReport_Normalize(t *testing.T) {
	r := &Report{Summary: "  shipped  ", Done: []string{" a ", "", "b"}, Commits: []CommitRef{{SHA: "8CA431A", URL: "https://github.com/x/y/commit/8ca431a"}}}
	require.NoError(t, r.Normalize())
	assert.Equal(t, ReportWorking, r.State, "default state")
	assert.Equal(t, "shipped", r.Summary)
	assert.Equal(t, []string{"a", "b"}, r.Done, "trimmed, blanks dropped")
	assert.Equal(t, "8ca431a", r.Commits[0].SHA)

	bad := []*Report{
		{Summary: ""},
		{Summary: "x", State: "done"},
		{Summary: "x", Commits: []CommitRef{{SHA: "zz"}}},
		{Summary: "x", Commits: []CommitRef{{SHA: "8ca431a", URL: "javascript:alert(1)"}}},
		{Summary: "x", ProgressDone: 3, ProgressTotal: 2},
		{Summary: strings.Repeat("x", 301)},
	}
	for _, b := range bad {
		require.Error(t, b.Normalize(), "%+v", b)
	}
}

func TestReport_Markdown(t *testing.T) {
	r := &Report{State: ReportReadyForReview, Summary: "done", Left: []string{"owner check"}, Commits: []CommitRef{{SHA: "8ca431a", Title: "feat", URL: "https://g/c"}}}
	md := r.Markdown()
	assert.Contains(t, md, "**ready for review** — done")
	assert.Contains(t, md, "Left:\n- owner check")
	assert.Contains(t, md, "[8ca431a](https://g/c) feat")
}
