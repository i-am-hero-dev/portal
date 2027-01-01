package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/automerge/mocks/stores"
	"iamhero.dev/internal/reaction"
	reactionmocks "iamhero.dev/internal/reaction/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
)

// everyHandOver is a project that has every hand-over reviewed, without tiers.
type everyHandOver struct{}

func (everyHandOver) ReviewEvery(context.Context, bson.ObjectID) (bool, error) { return true, nil }
func (everyHandOver) Repos(context.Context, bson.ObjectID) ([]string, error)   { return nil, nil }
func (everyHandOver) Reactions(context.Context, *taskmodel.Task) ([]tasktier.Reaction, bool, error) {
	return nil, false, nil
}

// The green pull request of a hosted session merges when the review of its head
// says ok, and only then. The rules of the merge and of the review are the real
// ones; GitHub and the stores are not.
func TestHostedSession_MergesOnlyAfterTheOK(t *testing.T) {
	for name, tc := range map[string]struct {
		state string // of the review; "" = nobody asked for one yet
		want  Action
		asked int
	}{
		"ok":             {reaction.StateOK, ActionMerge, 0},
		"no verdict yet": {reaction.StateRequested, ActionWait, 0},
		"not asked yet":  {"", ActionWait, 1},
		"back":           {reaction.StateBack, ActionBlock, 0},
		"no reviewer":    {reaction.StateExpired, ActionBlock, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, taskmodel.StatusReview)
			runs := stores.NewRunLister(t)
			runs.EXPECT().ListByTask(mock.Anything, w.tasks.task.ID, mock.Anything).Return([]*runnermodel.Run{{
				Mode: runnermodel.ModeAuto, Pipeline: runnermodel.SessionPipeline, State: runnermodel.RunCleaned,
				Deliveries: []runnermodel.Delivery{{Repo: "alice/portal", Branch: "hero/HERO-9", By: "app:iamhero", PRURL: "https://github.com/alice/portal/pull/7", PRNumber: 7}},
			}}, nil)
			w.act.Runs = StorageRuns{Store: runs}
			var reviews []reaction.Record
			if tc.state != "" {
				reviews = []reaction.Record{{Repo: "alice/portal", SHA: sha1, Review: tasktier.ReviewCheck, Holds: tasktier.HoldsBoth, State: tc.state}}
			}
			// The head gate and the gate of the asked reviews read those of this task.
			headRecords, askedRecords := reactionmocks.NewSeatRecords(t), reactionmocks.NewAskedRecords(t)
			headRecords.EXPECT().ByTask(mock.Anything, w.tasks.task.ID).Return(reviews, nil)
			askedRecords.EXPECT().ByTask(mock.Anything, w.tasks.task.ID).Return(reviews, nil)
			asked := 0
			said := newVerdicts(t, "")
			if tc.state == reaction.StateOK { // the workflow of the review posts it
				said.add(taskmodel.ReviewOK, sha1, "reviewer", actor.TypeSystem)
			}
			w.act.Reviews = &HeadGate{Verdicts: said.store, Records: headRecords, Models: said, Asked: &reaction.Gate{
				Records: askedRecords, Plan: &reaction.Planner{Settings: everyHandOver{}, Tiers: everyHandOver{}},
				Ask: func(context.Context, *taskmodel.Task, reaction.Head) error { asked++; return nil },
			}}
			assert.Equal(t, tc.want, w.run(t).Action)
			assert.Equal(t, tc.asked, asked)
			if tc.want == ActionMerge {
				assert.Equal(t, []string{sha1}, w.gh.repo.merges)
			} else {
				assert.Empty(t, w.gh.repo.merges)
			}
		})
	}
}
