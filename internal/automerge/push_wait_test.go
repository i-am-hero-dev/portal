package automerge

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prheads"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/temporaltest"
)

// headIs is GitHub, which has one last commit; nobody is told of it.
type headIs string

func (h headIs) Head(context.Context, string, string, int) (model.Live, error) {
	return model.Live{SHA: string(h), State: model.PROpen}, nil
}

func (headIs) HeadMoved(context.Context, bson.ObjectID, string, []int) error { return nil }

// The pull request told of its new head before the push did. The checks are green and
// the ok on the head comes before the first read of GitHub; no event follows it.
func TestWorkflow_AnOKBetweenTheHeadAndItsPush(t *testing.T) {
	event := &model.HeadEvent{Repo: "alice/portal", Before: sha2, Head: sha1}
	first := func(settled bool) func(*world) error {
		return func(w *world) error {
			a := &prheads.Activity{GitHub: headIs(sha1), Records: w.recs.store, Moves: headIs(sha1)}
			return a.Run(context.Background(), prheads.Input{TenantID: "u1", TaskID: w.in.TaskID, Repo: "alice/portal", Settled: settled})
		}
	}
	for name, tc := range map[string]struct {
		unknown bool                 // no push of the branch was ever told
		then    func(w *world) error // after the look number after
		after   int
		merged  bool
		again   bool // it is looked at because another pull request was settled
	}{
		"the first read":                     {then: first(false), after: 1, merged: true},
		"the settled read":                   {then: first(true), after: 3, merged: true},
		"the first read, looked at again":    {then: first(false), after: 1, merged: true, again: true},
		"no push is ever told":               {then: first(false), after: 1, merged: true, unknown: true},
		"the push, and no read before it":    {then: func(w *world) error { w.recs.rec.PushOwn(event); return nil }, after: 2, merged: true},
		"nothing: it is not merged, or said": {after: 99},
		"nothing, looked at again: the same": {after: 99, again: true},
	} {
		t.Run(name, func(t *testing.T) {
			w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
			w.act.Reviews = headGate(t, said, nil, w.tasks.task.ID)
			w.recs.rec.PRs = []model.PR{{Repo: "alice/portal", Number: 7, State: model.PROpen, Branch: "hero/HERO-9", HeadSHA: sha2}}
			w.recs.rec.Branches[0].LastSHA = sha2
			if tc.unknown {
				w.recs.rec.Branches = nil
			}
			w.recs.rec.FollowPR(&model.PR{Repo: "alice/portal", Number: 7, State: model.PROpen, Branch: "hero/HERO-9", HeadSHA: sha1}, event)
			said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)

			env := temporaltest.NewEnv()
			env.SetTestTimeout(time.Minute)
			env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
			calls := 0
			env.RegisterActivityWithOptions(func(ctx context.Context, in Input) (Result, error) {
				if in.PR != w.in.PR {
					return Result{Action: ActionBlock, Again: []Input{w.in}}, nil
				}
				calls++
				res, err := w.act.Run(ctx, in)
				if calls == tc.after {
					require.NoError(t, tc.then(w))
				}
				return res, err
			}, activityOptions())
			in := w.in
			if tc.again {
				in.PR = 8
			}
			env.ExecuteWorkflow(WorkflowName, in)
			require.NoError(t, env.GetWorkflowError())
			if tc.merged {
				assert.Equal(t, []string{sha1}, w.gh.repo.merges)
				assert.Equal(t, tc.after+1, calls)
				return
			}
			assert.Empty(t, w.gh.repo.merges)
			assert.Empty(t, w.tasks.comments)
			assert.Equal(t, mergeWaitSleeps+1, calls)
		})
	}
}
