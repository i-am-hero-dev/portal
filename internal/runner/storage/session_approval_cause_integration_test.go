//go:build integration

package storage_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// ended publishes a turn that asked for Bash, was cancelled at that request and failed.
func (a *approvalList) ended(request string) {
	a.t.Helper()
	var rows []model.SessionEvent
	for i, e := range []agent.Event{
		{Kind: agent.EventApproval, Approval: &agent.Approval{ID: request, Tool: "Bash"}},
		{Kind: agent.EventApprovalDone, Approval: &agent.Approval{ID: request, Tool: "Bash", Outcome: "cancelled"}},
		{Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{IsError: true}},
	} {
		raw, err := json.Marshal(e)
		require.NoError(a.t, err)
		row := model.SessionEvent{Key: fmt.Sprintf("h:%d", i+1), Seq: int64(i + 1), Kind: string(e.Kind), Payload: string(raw)}
		if e.Approval != nil {
			row.Request = model.RequestHash(request)
		}
		rows = append(rows, row)
	}
	_, err := a.sessions.Publish(a.ctx, a.run, rows, model.SessionRange{First: 1, Last: int64(len(rows))})
	require.NoError(a.t, err)
}

// The handoff that came after a full list is what the run and the comment name at the end.
func TestSessionStore_TheNewestHandoffIsTheCauseAtTheEnd(t *testing.T) {
	a := newApprovalList(t)
	review := bson.NewObjectID()
	require.NoError(t, a.runs.Set(a.ctx, "alice", a.run.ID, bson.D{{Key: "reviewCommit", Value: model.CommitReview{SHA: "a1b2c3d4", ReviewID: review}}}))

	// The last request has the smallest hash: a list that is cut in the order of the hashes loses it.
	requests := make([]string, model.MaxApprovalLog+1)
	for i := range requests {
		requests[i] = fmt.Sprintf("req-%d", i)
	}
	slices.SortFunc(requests, func(x, y string) int { return cmp.Compare(model.RequestHash(y), model.RequestHash(x)) })
	for i, id := range requests {
		a.sync(proto.SessionApproval{Handle: fmt.Sprintf("h-%d", i), Request: id, Tool: "Bash", Reason: "no", Since: utc.Now()})
	}
	a.ended(requests[len(requests)-1])
	require.Empty(t, a.sync())
	require.NoError(t, a.runs.Set(a.ctx, "alice", a.run.ID, bson.D{{Key: "state", Value: model.RunFailed}, {Key: "reason", Value: "agent turn failed"}}))

	reviewed := &taskmodel.Task{ID: a.run.TaskID, TenantID: "alice", Key: "DEMO-1", ReviewHold: &taskmodel.ReviewHold{ID: review, SHA: "a1b2c3d4"}}
	tasks, written, reviews := taskmocks.NewStorage(t), taskmocks.NewCommentStorage(t), svcmocks.NewReviewEnder(t)
	tasks.EXPECT().FindByID(mock.Anything, a.run.TaskID).Return(reviewed, nil)
	written.EXPECT().FindByTaskID(mock.Anything, a.run.TaskID).Return(nil, nil)
	reviews.EXPECT().EndReview(mock.Anything, a.run.TaskID.Hex(), review.Hex()).Return(nil).Once()
	var said []string
	ends := &service.CommitReviewEnds{Runs: a.runs, Trail: a.sessions, Tasks: tasks, Written: written, Reviews: reviews,
		Comment: func(_ context.Context, _, _ bson.ObjectID, text string) error {
			said = append(said, text)
			return nil
		}}
	require.NoError(t, ends.RunEnded(t.Context(), "alice", a.run.ID))

	const want = "the judge left its request for the tool Bash to a person, and nobody answered"
	got := a.stored()
	assert.Equal(t, want, got.CommitReview.Cause)
	assert.Equal(t, want, got.Reason)
	assert.True(t, got.CommitReview.NoVerdict)
	require.Len(t, said, 1)
	assert.Contains(t, said[0], want)
}
