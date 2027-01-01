package automerge

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// redBuild is a pull request with an ok whose build, started by the label, ended red.
func redBuild(t *testing.T) *world {
	t.Helper()
	w, _ := cutCIWorld(t)
	w.newRun(1, "completed", "failure", "boom")
	said := map[string]bool{} // a comment is said once, however often a look comes to it
	w.keys.ExpectedCalls = nil
	w.keys.EXPECT().Reserve(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ bson.ObjectID, key string) (bool, error) {
		first := !said[key]
		said[key] = true
		return first, nil
	}).Maybe()
	return w
}

func (w *world) askBuild(t *testing.T) bson.ObjectID {
	t.Helper()
	b := &model.HandBuild{ID: bson.NewObjectID(), Repo: "alice/portal", Number: 7, SHA: sha1, At: w.act.now(), State: model.BuildAsked}
	require.NoError(t, w.recs.rec.AddBuild(b, nil))
	return b.ID
}

func (w *world) built() model.HandBuild { return w.recs.rec.Builds[len(w.recs.rec.Builds)-1] }

func TestBuild_GreenMerges(t *testing.T) {
	w := redBuild(t)
	w.tasks.task.Status = taskmodel.StatusInProgress // the red build sent it back
	w.askBuild(t)

	assert.Equal(t, ActionWait, w.run(t).Action)
	w.onceByLabel(t, "")
	assert.Equal(t, model.BuildRequested, w.built().State)

	w.addCheck(2, "build", "completed", "success", "")
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Equal(t, []string{sha1}, w.gh.repo.merges)
}

func TestBuild_WaitsForTheRun(t *testing.T) {
	w := redBuild(t)
	w.askBuild(t)
	w.run(t)

	res := w.run(t) // GitHub does not list the new run yet

	assert.Equal(t, ActionWait, res.Action)
	assert.Empty(t, w.tasks.moves, "the old red sends nothing back")
}

func TestBuild_TwoLooksAtOnce(t *testing.T) {
	w := redBuild(t)
	w.askBuild(t)
	w.gh.repo.labelling = func() { w.run(t) } // a second look while the label is put on

	w.run(t)

	w.onceByLabel(t, "one label")
	assert.Len(t, w.tasks.comments, 1)
}

func TestBuild_TheAnswerIsLost(t *testing.T) {
	w := redBuild(t)
	w.askBuild(t)
	w.gh.repo.labelFail = errors.New("connection reset")

	w.run(t)
	w.run(t)

	w.onceByLabel(t, "no second label")
	assert.Equal(t, model.BuildReserved, w.built().State)
	assert.Empty(t, w.tasks.comments, "no label is confirmed")
}

func TestBuild_TheLabelIsRefused(t *testing.T) {
	w := redBuild(t)
	w.askBuild(t)
	w.gh.repo.labelDown = ErrLabelRefused

	w.run(t)

	assert.Equal(t, model.BuildRefused, w.built().State)
	require.NoError(t, model.CanBuild(w.recs.rec.Builds, w.act.now()), "not counted")
}

func TestBuild_RefusedByGitHubState(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(w *world)
		why    string
	}{
		"no ok":   {func(w *world) { w.act.Reviews = &fakeReviews{reaction.Hold{Why: "no review yet"}} }, "no ok"},
		"running": {func(w *world) { w.addCheck(2, "build", "in_progress", "", "") }, "queued or running"},
		"green":   {func(w *world) { w.addCheck(2, "build", "completed", "success", "") }, "already green"},
	} {
		w := redBuild(t)
		w.askBuild(t)
		tc.change(w)

		w.run(t)

		w.nothingStarted(t, name)
		assert.Equal(t, model.BuildRefused, w.built().State, name)
		assert.Contains(t, w.built().Why, tc.why, name)
	}
}

func TestBuild_NothingAfterAPush(t *testing.T) {
	w := redBuild(t)
	w.askBuild(t)
	w.gh.repo.pr.HeadSHA = "2222222222222222222222222222222222222222"

	w.run(t)

	w.nothingStarted(t, "moved head")
}
