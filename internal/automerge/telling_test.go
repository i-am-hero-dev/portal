package automerge

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// A look found that the head may not be merged. Another one, with newer facts, is
// about to merge while the first moves the task or writes the comment: it waits
// until the task was told.
func TestSettle_NoMergeStartsWhileTheTaskIsTold(t *testing.T) {
	for _, during := range []string{"the move", "the comment"} {
		t.Run(during, func(t *testing.T) {
			w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
			at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
			said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
			w.act.Now, w.act.Reviews = func() time.Time { return at }, headGate(t, said, nil, w.tasks.task.ID)
			looked := false
			other := func() {
				looked = true
				assert.Equal(t, Result{Action: ActionWait, Reason: mergeWait}, w.run(t))
				assert.Empty(t, w.gh.repo.merges)
			}
			if during == "the move" {
				w.tasks.moving = other
			} else {
				w.tasks.saying = other
			}
			res, err := w.act.settle(tenant.Set(context.Background(), "u1"), w.in, w.tasks.task, Decision{Action: ActionFail, Reason: "a check failed"})
			require.NoError(t, err)
			assert.True(t, looked)
			assert.Equal(t, ActionFail, res.Action)
			require.Len(t, w.tasks.comments, 1)
			assert.True(t, w.recs.rec.AutoMerges[0].Telling.IsZero())

			assert.Equal(t, ActionMerge, w.run(t).Action, "the task was told: the other look merges")
			assert.Len(t, w.gh.repo.merges, 1)
		})
	}
}

// The comment fails: the head is let go, and the retry says it.
func TestSettle_AFailedCommentLetsTheHeadGo(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.reserves("+a", "ra", "+a")
	ctx, no := tenant.Set(context.Background(), "u1"), Decision{Action: ActionBlock, Reason: "a conflict"}
	w.tasks.failNext = 1
	_, err := w.act.settle(ctx, w.in, w.tasks.task, no)
	require.Error(t, err)
	assert.True(t, w.recs.rec.AutoMerges[0].Telling.IsZero())
	res, err := w.act.settle(ctx, w.in, w.tasks.task, no)
	require.NoError(t, err)
	assert.Equal(t, ActionBlock, res.Action)
	assert.Len(t, w.tasks.comments, 1)
}

// The task was told but the head could not be let go: the look has still ended
// well, and the next merge waits until the hold is too old.
func TestSettle_TheHeadIsNotLetGo(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	w.act.Now = func() time.Time { return at }
	w.tasks.saying = func() { w.recs.failsNext() }
	res, err := w.act.settle(tenant.Set(context.Background(), "u1"), w.in, w.tasks.task, Decision{Action: ActionBlock, Reason: "a conflict"})
	require.NoError(t, err)
	assert.Equal(t, ActionBlock, res.Action)
	assert.Equal(t, ActionWait, w.run(t).Action)
	at = at.Add(mergeWaitSleeps * waitEvery)
	assert.Equal(t, ActionMerge, w.run(t).Action)
}

// Another look merged the head while this one read its commits: GitHub is not
// called again.
func TestMerge_MergedWhileTheCommitsAreRead(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.gh.repo.listing = func() {
		w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeMerged, At: w.act.now()})
	}
	assert.Equal(t, Result{Action: ActionIgnore, Reason: alreadyMerged}, w.run(t))
	assert.Empty(t, w.gh.repo.merges)
	assert.Empty(t, w.tasks.comments)
}

// Looks are busy with every head the record has room for: a new one waits.
func TestMerge_NoRoomForAnotherHead(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	w.act.Now = func() time.Time { return at }
	for n := range model.MaxAutoMerges {
		w.recs.rec.SetAutoMerge(&model.AutoMerge{Repo: "alice/portal", Number: 100 + n, SHA: sha2, Outcome: model.AutoMergeMerging, At: at, Attempt: bson.NewObjectID()})
	}
	assert.Equal(t, Result{Action: ActionWait, Reason: mergeWait}, w.run(t))
	assert.Empty(t, w.gh.repo.merges)
}

// A pull request looked at for another one waits for the tier file first and for
// another look after that: the first wait takes nothing from the second.
func TestWorkflow_RunAgainHasABudgetForEachWait(t *testing.T) {
	env := (&testsuite.WorkflowTestSuite{}).NewTestWorkflowEnvironment()
	looks := 0
	env.RegisterActivityWithOptions(func(_ context.Context, in Input) (Result, error) {
		if in.PR == 8 {
			return Result{Action: ActionMerge, Again: []Input{{PR: 7}}}, nil
		}
		if looks++; looks <= fileWaitSleeps {
			return Result{Action: ActionWait, Reason: tasktier.FileWaitPrefix + ": x"}, nil
		}
		return Result{Action: ActionWait, Reason: mergeWait}, nil
	}, activityOptions())
	began := env.Now()
	env.ExecuteWorkflow(Workflow, Input{PR: 8})
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, fileWaitSleeps+mergeWaitSleeps+1, looks)
	assert.Equal(t, (fileWaitSleeps+mergeWaitSleeps)*waitEvery, env.Now().Sub(began).Truncate(time.Second))
}
