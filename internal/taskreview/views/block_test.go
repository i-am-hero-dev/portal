package views_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskreview/views"
	"iamhero.dev/pkg/utc"
)

func render(t *testing.T, v *views.BlockView) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, views.Block(v).Render(context.Background(), &b))
	return b.String()
}

// The reason is the model's text and the quote is an agent's: neither may come
// out as live markup.
func TestBlock_EscapesTheReasonAndTheQuote(t *testing.T) {
	payloads := `<img src=x onerror=alert(1)><script>alert(1)</script>[x](javascript:alert(1))`
	out := render(t, &views.BlockView{TaskID: "t", Now: utc.Now(), CanReverse: true, Review: &taskmodel.PRDReview{
		State: taskmodel.PRDReviewAgainst, Reason: payloads, OwnerAsked: payloads, At: utc.Now(),
	}})
	assert.NotContains(t, out, "<img src=x")
	assert.NotContains(t, out, "<script>alert")
	assert.Contains(t, out, "&lt;img src=x")
	assert.Contains(t, out, "REVERSE THE VERDICT")
}

func TestBlock_NothingDrawnWithoutAReview(t *testing.T) {
	out := render(t, &views.BlockView{TaskID: "t"})
	assert.Contains(t, out, `id="task-review"`)
	assert.NotContains(t, out, "PRD review")
}

// While the review runs the block polls; after its deadline it does not, and
// says the task is not locked.
func TestBlock_PollsOnlyWhileTheReviewRuns(t *testing.T) {
	now := utc.Now()
	running := &views.BlockView{TaskID: "t", Now: now, Review: &taskmodel.PRDReview{State: taskmodel.PRDReviewPending, At: now}}
	assert.Contains(t, render(t, running), "poll-30s from:body")
	assert.Contains(t, render(t, running), "REVIEWING")

	late := &views.BlockView{TaskID: "t", Now: now, Review: &taskmodel.PRDReview{State: taskmodel.PRDReviewPending, At: now.Add(-taskmodel.PRDReviewDeadline - time.Minute)}}
	out := render(t, late)
	assert.NotContains(t, out, "poll-30s from:body")
	assert.Contains(t, out, "not locked any more")
}

// No reverse button unless the verdict changed the task.
func TestBlock_ReverseOnlyWhenAsked(t *testing.T) {
	r := &taskmodel.PRDReview{State: taskmodel.PRDReviewFits, At: utc.Now()}
	assert.NotContains(t, render(t, &views.BlockView{TaskID: "t", Now: utc.Now(), Review: r}), "REVERSE THE VERDICT")
}

// A proposal after a PRD change is shown only when it says something new, and
// its reason is a model's text: escaped like the verdict's.
func TestBlock_ShowsAProposalThatDiffersAndEscapesIt(t *testing.T) {
	r := &taskmodel.PRDReview{State: taskmodel.PRDReviewFits, At: utc.Now(), Proposal: &taskmodel.PRDProposal{
		State: taskmodel.PRDReviewAgainst, Reason: "<script>alert(1)</script>", At: utc.Now(),
	}}
	out := render(t, &views.BlockView{TaskID: "t", Now: utc.Now(), Review: r})
	assert.Contains(t, out, "AGAINST THE GOALS")
	assert.Contains(t, out, "new PRD")
	assert.NotContains(t, out, "<script>alert")

	r.Proposal.State = taskmodel.PRDReviewFits
	assert.NotContains(t, render(t, &views.BlockView{TaskID: "t", Now: utc.Now(), Review: r}), ">new PRD<")
}
