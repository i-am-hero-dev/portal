//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
	"iamhero.dev/pkg/tenant"
)

const (
	repo    = "acme/app"
	records = "task_deliveries"
)

var noon = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// step is one transition, as its caller runs it.
type step func(d *model.Delivery) error

func entryOf(outcome string, at time.Time) *model.AutoMerge {
	return &model.AutoMerge{Repo: repo, Number: 7, SHA: "b", Outcome: outcome, At: at}
}

func attemptAt(id bson.ObjectID, at time.Time) *model.AutoMerge {
	e := entryOf(model.AutoMergeMerging, at)
	e.Attempt = id
	return e
}

func start(id bson.ObjectID) step {
	return func(d *model.Delivery) error { return d.StartMerging(attemptAt(id, noon)) }
}

func settle(d *model.Delivery) error {
	e := entryOf(model.AutoMergeNotMerged, noon)
	e.Telling = bson.NewObjectID()
	return d.Settle(e)
}

func hold(d *model.Delivery) error {
	return d.HoldPR(repo, 7, &model.PRHold{ID: bson.NewObjectID(), Reason: "count the rows", At: noon})
}

// begin gives the merge of the head to a look.
func begin(look bson.ObjectID, at time.Time) step {
	return func(d *model.Delivery) error {
		return d.BeginFinish(&model.MergeFinish{Repo: repo, Number: 7, SHA: "b", MergeSHA: "m", By: look}, &model.PR{}, at)
	}
}

func tellMerged(look bson.ObjectID) step {
	return func(d *model.Delivery) error { return d.TellMerged(entryOf(model.AutoMergeMerged, noon), look) }
}

func seenMerged(d *model.Delivery) error {
	if !d.MergeSeen(&model.MergeFinish{Repo: repo, Number: 7, SHA: "b"}) {
		return model.ErrUnchanged
	}
	return nil
}

func tellUnanswered(d *model.Delivery) error {
	return d.HoldUnanswered(repo, 7, bson.NewObjectID(), noon)
}

// both is one step after the other.
func both(steps ...step) step {
	return func(d *model.Delivery) error {
		for _, s := range steps {
			if err := s(d); err != nil {
				return err
			}
		}
		return nil
	}
}

// race stores a record with an open pull request, changed by setup, and runs both steps on
// it at once: they start from the same read, and second is saved first. So first is refused
// by the version, starts over on what second made of it, and says what it finds.
func race(t *testing.T, setup, first, second step) (one, two error, d *model.Delivery) {
	t.Helper()
	store := storage.New(dockermongo.OwnDatabase(t))
	ctx := tenant.Set(context.Background(), "u1")
	require.NoError(t, store.EnsureIndexes(ctx))
	of := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", PRs: []model.PR{
		{Repo: repo, Number: 7, State: model.PROpen, Branch: "hero/DEMO-1", HeadSHA: "b"},
	}}
	if setup != nil {
		require.NoError(t, setup(of))
	}
	require.NoError(t, store.Save(ctx, of))
	runs := 0
	_, saved, err := delivery.Change(ctx, store, of, func(d *model.Delivery) bool {
		if runs++; runs == 1 { // first has read the record, and has not saved it yet
			_, _, serr := delivery.Change(ctx, store, of, func(d *model.Delivery) bool {
				two = second(d)
				return two == nil
			})
			require.NoError(t, serr)
		}
		one = first(d)
		return one == nil
	})
	require.NoError(t, err)
	assert.Equal(t, 2, runs, "the save of the first one was stale")
	assert.Equal(t, one == nil, saved)
	d, err = store.Find(ctx, of.TaskID)
	require.NoError(t, err)
	return one, two, d
}

func TestTransitions_TwoOfOneAttemptAtOnce(t *testing.T) {
	attempt := attemptAt(bson.NewObjectID(), noon)
	started := func(d *model.Delivery) error { return d.StartMerging(attempt) }
	stop := func(d *model.Delivery) error { return d.StopMerging(attempt) }
	old := func(d *model.Delivery) error { return d.StartMerging(attemptAt(attempt.Attempt, noon.Add(-time.Hour))) }
	one, two := bson.NewObjectID(), bson.NewObjectID()
	mine, tell := begin(one, noon), tellMerged(one)
	died := both(started, begin(one, noon.Add(-time.Hour)))
	for name, tc := range map[string]struct {
		setup, first, second step
		why                  error
		left                 string // the outcome of the entry, "" for none
	}{
		"both take it back":                    {started, stop, stop, model.ErrGone, ""},
		"both begin to finish it":              {started, mine, begin(two, noon), model.ErrBusy, model.AutoMergeMerging},
		"both take it over from one that died": {died, begin(two, noon), begin(bson.NewObjectID(), noon), model.ErrBusy, model.AutoMergeMerging},
		"told when it was taken over":          {died, tell, begin(two, noon), model.ErrOvertaken, model.AutoMergeMerging},
		"both tell the merge":                  {both(started, mine), tell, tell, model.ErrMerged, model.AutoMergeMerged},
		"taken back when it is told":           {both(started, mine), stop, tell, model.ErrGone, model.AutoMergeMerged},
		"both start it":                        {nil, started, started, model.ErrStarted, model.AutoMergeMerging},
		"both say that it got no answer":       {old, tellUnanswered, tellUnanswered, model.ErrBusy, model.AutoMergeMerging},
		"no answer, when it is finished":       {old, tellUnanswered, mine, model.ErrMerged, model.AutoMergeMerging},
		"finished, when nobody knows of it":    {old, mine, tellUnanswered, model.ErrBusy, model.AutoMergeMerging},
		"another attempt when this is merged":  {started, start(bson.NewObjectID()), seenMerged, model.ErrToFinish, model.AutoMergeMerging},
		"a verdict when this is merged":        {old, settle, seenMerged, model.ErrToFinish, model.AutoMergeMerging},
	} {
		t.Run(name, func(t *testing.T) {
			one, two, d := race(t, tc.setup, tc.first, tc.second)
			require.NoError(t, two)
			require.ErrorIs(t, one, tc.why)
			assert.EqualValues(t, 2, d.Version, "one of the two is saved")
			if tc.left == "" {
				assert.Empty(t, d.AutoMerges)
				return
			}
			require.Len(t, d.AutoMerges, 1)
			assert.Equal(t, tc.left, d.AutoMerges[0].Outcome)
			assert.Empty(t, d.AutoMerges[0].Under)
		})
	}
}

func TestTransitions_VerdictAgainstMergeStart(t *testing.T) {
	one, two, d := race(t, nil, settle, start(bson.NewObjectID()))
	require.NoError(t, two)
	require.ErrorIs(t, one, model.ErrBusy)
	assert.Equal(t, model.AutoMergeMerging, d.AutoMerges[0].Outcome)

	one, two, d = race(t, nil, start(bson.NewObjectID()), settle)
	require.NoError(t, two)
	require.ErrorIs(t, one, model.ErrBusy)
	assert.Equal(t, model.AutoMergeNotMerged, d.AutoMerges[0].Outcome)
}

func TestTransitions_HoldAgainstMergeStart(t *testing.T) {
	one, two, d := race(t, nil, hold, start(bson.NewObjectID()))
	require.NoError(t, two)
	require.ErrorIs(t, one, model.ErrMerging)
	assert.Nil(t, d.PRs[0].Hold())

	one, two, d = race(t, nil, start(bson.NewObjectID()), hold)
	require.NoError(t, two)
	require.ErrorIs(t, one, model.ErrOnHold)
	assert.NotNil(t, d.PRs[0].Hold())
	assert.Empty(t, d.AutoMerges)

	one, two, d = race(t, nil, hold, seenMerged)
	require.NoError(t, two)
	require.ErrorIs(t, one, model.ErrMerging, "it is merged, and its event did not come yet")
	assert.Nil(t, d.PRs[0].Hold())
}

// The save went through, its answer was lost, and the caller runs the transition again.
func TestTransitions_LostAnswerOfTheSave(t *testing.T) {
	attempt, look := bson.NewObjectID(), bson.NewObjectID()
	started, mine := start(attempt), begin(look, noon)
	old := func(d *model.Delivery) error { return d.StartMerging(attemptAt(attempt, noon.Add(-time.Hour))) }
	for name, tc := range map[string]struct {
		setup, do step
		why       error
	}{
		"start a merge":     {nil, started, model.ErrStarted},
		"take it back":      {started, func(d *model.Delivery) error { return d.StopMerging(attemptAt(attempt, noon)) }, model.ErrGone},
		"record a verdict":  {nil, settle, model.ErrBusy},
		"put on hold":       {nil, hold, model.ErrOnHold},
		"begin to finish":   {started, mine, model.ErrBusy},
		"the merge is told": {both(started, mine), tellMerged(look), model.ErrMerged},
		"let the merge go":  {both(started, mine), func(d *model.Delivery) error { return d.LeaveFinish(look) }, model.ErrGone},
		"the merge is seen": {old, seenMerged, model.ErrUnchanged},
		"nobody knows":      {old, tellUnanswered, model.ErrBusy},
	} {
		t.Run(name, func(t *testing.T) {
			ses := dockermongo.OwnDatabase(t)
			db := faults.NewMongo(t, dockermongo.SharedURI(t), ses.Collection(records).Database().Name())
			ctx := tenant.Set(context.Background(), "u1")
			stored := storage.New(ses)
			require.NoError(t, stored.EnsureIndexes(ctx))
			of := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", PRs: []model.PR{
				{Repo: repo, Number: 7, State: model.PROpen, Branch: "hero/DEMO-1", HeadSHA: "b"},
			}}
			if tc.setup != nil {
				require.NoError(t, tc.setup(of))
			}
			require.NoError(t, stored.Save(ctx, of))
			db.LoseAnswer(records, 1)
			failing := storage.New(db.Session())
			var refused error
			run := func() (bool, error) {
				_, saved, err := delivery.Change(ctx, failing, of, func(d *model.Delivery) bool {
					refused = tc.do(d)
					return refused == nil
				})
				return saved, err
			}

			_, err := run()
			require.ErrorIs(t, err, faults.ErrInjected)
			after, err := stored.Find(ctx, of.TaskID)
			require.NoError(t, err)
			assert.EqualValues(t, 2, after.Version, "MongoDB has it")

			saved, err := run()
			require.NoError(t, err)
			assert.False(t, saved)
			require.ErrorIs(t, refused, tc.why)
			again, err := stored.Find(ctx, of.TaskID)
			require.NoError(t, err)
			assert.Equal(t, after, again, "applied once")
		})
	}
}
