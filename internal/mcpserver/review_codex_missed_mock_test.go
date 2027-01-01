package mcpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// rvGivenUp is the record of a review by Codex that got no reviewer, in state.
func rvGivenUp(v *rvRig, state string) reaction.Record {
	rec, _ := v.rvRecord(tasktier.HoldsBoth)
	ended := utc.Now()
	rec.State, rec.EndedAt = state, &ended
	return rec
}

// rvHead is the delivery record of WORK-1 whose open pull request ends at head.
func rvHead(v *rvRig, head string, old ...string) *deliverymodel.Delivery {
	return &deliverymodel.Delivery{TaskID: v.work.ID, TaskKey: "WORK-1", PRs: []deliverymodel.PR{
		{Repo: "acme/app", Number: 7, State: deliverymodel.PROpen, Branch: "hero/WORK-1", HeadSHA: head, OldHeads: old},
	}}
}

// The review by Codex that the tier asked for was given up: start_review tells the task
// service that Codex is still needed and since when, so an ok from before does not count.
func TestStartReview_CodexAfterItGotNoReviewer(t *testing.T) {
	for name, c := range map[string]struct {
		state, reviewer, session string
		codex                    bool
	}{
		"failed, Codex reads":  {reaction.StateFailed, "Codex", rvCodex, true},
		"expired, Codex reads": {reaction.StateExpired, "Codex", rvCodex, true},
		"another model reads":  {reaction.StateFailed, "Claude", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			rec := rvGivenUp(v, c.state)
			v.asked(rec)
			v.delivery(rvHead(v, rvSHA), delivery.Belongs{Own: true})
			in := v.starts()
			v.serve().must("start_review", rvStartArgs(c.reviewer, c.session))
			assert.Equal(t, c.codex, in.ByCodex)
			needed, after, err := in.CodexNeeded(context.Background())
			require.NoError(t, err)
			assert.True(t, needed)
			assert.Equal(t, *rec.EndedAt, after)
			if c.codex {
				lacking, err := in.Lacking(context.Background())
				require.NoError(t, err)
				assert.True(t, lacking, "a verdict at a later commit does not speak for it")
			}
		})
	}
}

// While the pull request has another head the commit is refused; the refusal of the task
// service, such as a commit that has its verdict, is what the caller reads.
func TestStartReview_CodexAfterTheHeadCameBack(t *testing.T) {
	next := strings.Repeat("b", 40)
	t.Run("another head", func(t *testing.T) {
		v := newRVRig(t)
		v.delivery(rvHead(v, next, rvSHA), delivery.Belongs{Own: true})
		assert.Contains(t, v.serve().refused("start_review", rvStartArgs("Codex", rvCodex)), "is not the last commit")
	})
	t.Run("back again", func(t *testing.T) {
		v := newRVRig(t)
		v.delivery(rvHead(v, rvSHA, next), delivery.Belongs{Own: true})
		rec := rvGivenUp(v, reaction.StateFailed)
		rec.Stale = true
		v.asked(rec)
		// The task service refuses the one whose start does not say that Codex reads it.
		v.handoffs.EXPECT().StartReview(mock.Anything, v.work.ID.Hex(), mock.MatchedBy(func(in *task.ReviewStartInput) bool { return !in.ByCodex })).
			Return(nil, task.ErrAlreadyReviewed).Once()
		assert.Contains(t, v.serve().refused("start_review", rvStartArgs("Claude", "")), "reviewed already")
		in := v.starts()
		v.must("start_review", rvStartArgs("Codex", rvCodex))
		assert.True(t, in.ByCodex)
		needed, after, err := in.CodexNeeded(context.Background())
		require.NoError(t, err)
		assert.True(t, needed)
		assert.Equal(t, *rec.EndedAt, after)
		lacking, err := in.Lacking(context.Background())
		require.NoError(t, err)
		assert.True(t, lacking)
	})
}

// Codex reads after the ok of another model: that is the second review of the task, so a
// should sends nothing back, also when the commit had missed its Codex review.
func TestCodexReview_ALateShouldIsRefused(t *testing.T) {
	v := newRVRig(t)
	v.asCodex()
	v.said = []*taskmodel.Comment{{AuthorID: "tok-work#7-200-6", CreatedAt: utc.Now(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: rvSHA}}}
	v.asked()
	id := v.held(rvSHA)
	args := v.verdict(id, "back")
	args["session_id"], args["points"] = rvCodex, rvFinding("should", "the empty name is accepted")
	assert.Contains(t, v.serve().refused("review_task", args), "from the second on only a blocker sends it back")
}
