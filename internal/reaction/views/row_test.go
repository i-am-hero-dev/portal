package views

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/tasktier"
)

func render(t *testing.T, rs ...reaction.Record) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, Row(&RowView{TaskID: "65f1a2b3c4d5e6f708192a3b", Records: rs}).Render(context.Background(), &b))
	return b.String()
}

func TestRow_ShowsEachReviewOfTheCurrentCommit(t *testing.T) {
	asked := []reaction.Attempt{{RunID: bson.NewObjectID(), Model: "claude-sonnet-5-6"}}
	out := render(t,
		reaction.Record{Review: tasktier.ReviewSecurity, SHA: "1a2b3c4d5e", State: reaction.StateRequested, Holds: tasktier.HoldsNone},
		reaction.Record{Review: tasktier.ReviewCheck, SHA: "1a2b3c4d5e", State: reaction.StateBack, Holds: tasktier.HoldsBoth, Attempts: asked},
		reaction.Record{Review: tasktier.ReviewCheck, SHA: "99999999", State: reaction.StateOK, Stale: true},
	)
	assert.Contains(t, out, "security:")
	assert.Contains(t, out, ">requested<")
	assert.Contains(t, out, "1a2b3c4d · nothing waits for it")
	assert.Contains(t, out, ">back<")
	assert.Contains(t, out, "1a2b3c4d · by claude-sonnet-5-6 · merging and closing wait")
	assert.NotContains(t, out, "99999999", "a replaced commit's review is history")
	assert.NotContains(t, out, " hidden>")
}

func TestRow_WithoutReviewsKeepsAHiddenPlaceThatWakes(t *testing.T) {
	out := render(t)
	assert.Contains(t, out, " hidden>")
	assert.Contains(t, out, "run-changed-65f1a2b3c4d5e6f708192a3b from:body")
}

// A reason may quote what a runner sent.
func TestRow_ReasonIsText(t *testing.T) {
	out := render(t, reaction.Record{Review: tasktier.ReviewCheck, SHA: "1a2b3c4d", State: reaction.StateFailed, Reason: `<img src=x onerror="alert(1)">`})
	assert.Contains(t, out, "no reviewer")
	assert.NotContains(t, out, "<img")
}

func TestRow_CodexSaysWhomItWaitsFor(t *testing.T) {
	r := reaction.Record{Review: tasktier.ReviewCodex, SHA: "1a2b3c4d5e", State: reaction.StateRequested, Holds: tasktier.HoldsMerge}
	assert.Contains(t, render(t, r), "1a2b3c4d · not sent to Codex yet · merging waits")
	r.Attempts = []reaction.Attempt{{RunID: bson.NewObjectID(), Model: reaction.CodexModel, Session: "codex-0199abcdef"}}
	out := render(t, r)
	assert.Contains(t, out, ">asked<")
	assert.Contains(t, out, "asked session 0199abcd · merging waits")
	r.State = reaction.StateBack
	assert.Contains(t, render(t, r), "by session 0199abcd")
	r.State, r.Attempts = reaction.StateExpired, nil
	assert.Contains(t, render(t, r), "1a2b3c4d · merging waits", "the reason says that nobody was asked")
}

// The one who was asked first did not give a verdict that another review gave.
func TestRow_AVerdictOfAnotherReview(t *testing.T) {
	for _, kind := range []string{tasktier.ReviewCheck, tasktier.ReviewCodex} {
		r := reaction.Record{Review: kind, SHA: "1a2b3c4d5e", State: reaction.StateOK, Taken: true, Attempts: []reaction.Attempt{{RunID: bson.NewObjectID(), Model: "claude-sonnet-5-6", Session: "codex-0199abcdef"}}}
		out := render(t, r)
		assert.Contains(t, out, "1a2b3c4d · verdict of another review, see comments")
		assert.NotContains(t, out, "by claude")
		assert.NotContains(t, out, "by session")
	}
}
