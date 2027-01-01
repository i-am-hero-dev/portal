package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// The stop of the chain is in the filing alone: a harm sends a findings collector back.
func TestReviewTask_AHarmSendsACollectorBack(t *testing.T) {
	v := newRVRig(t)
	v.work.CreatedBy = &taskmodel.Creator{Type: string(actor.TypeSystem), ID: "review-follow-up"}
	id := v.held(rvSHA)
	stored := v.stores()
	v.answered(id, rvSHA)
	v.sentBack()
	v.serve()

	args := v.verdict(id, taskmodel.ReviewBack)
	lost := rvFinding("blocker", "the list is lost")
	lost[0]["harm"] = taskmodel.HarmDataLoss
	args["points"] = lost
	v.must("review_task", args)
	assert.Equal(t, taskmodel.ReviewBack, stored.review.Verdict)
	assert.Equal(t, taskmodel.StatusInProgress, v.work.Status)
}

// The first review of a findings collector is as for any task: a should that production
// hits now sends it back.
func TestReviewTask_AFirstShouldSendsACollectorBack(t *testing.T) {
	v := newRVRig(t)
	v.work.CreatedBy = &taskmodel.Creator{Type: string(actor.TypeSystem), ID: "review-follow-up"}
	id := v.held(rvSHA)
	stored := v.stores()
	v.answered(id, rvSHA)
	v.sentBack()
	v.serve()

	args := v.verdict(id, taskmodel.ReviewBack)
	args["points"] = rvFinding("should", "the page is empty")
	v.must("review_task", args)
	assert.Equal(t, taskmodel.ReviewBack, stored.review.Verdict)
	assert.Empty(t, stored.review.FollowUps)
}
