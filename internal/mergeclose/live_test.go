package mergeclose

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// The deploy came before the last pull request was settled: this look is the only one
// that can start the production checks.
func TestActivity_StartsTheProductionChecks(t *testing.T) {
	released := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	var told []time.Time
	var fail error
	look := func(w *world) (string, error) {
		w.rec.TaskID = w.task.ID
		a := &Activity{Records: w, Tasks: w, Rule: w, Said: w, Live: func(_ context.Context, id bson.ObjectID, since time.Time) error {
			assert.Equal(t, w.task.ID, id)
			told = append(told, since)
			return fail
		}}
		return a.Run(context.Background(), Input{TenantID: "acme", TaskID: w.task.ID.Hex()})
	}
	w := newWorld()
	w.refuses = errx.Conflict("DEMO-1 cannot be closed yet: scenario S1 was not checked")
	_, err := look(w)
	require.NoError(t, err)
	assert.Empty(t, told, "not deployed: the marker starts them")

	w.rec.Commits[0].ReleasedAt = released
	why, err := look(w)
	require.NoError(t, err)
	assert.Equal(t, []time.Time{released}, told)
	assert.Contains(t, why, "S1 was not checked", "it stays open until they passed")

	fail = errors.New("no temporal")
	_, err = look(w)
	require.Error(t, err, "tried again")

	fail = errx.Forbidden("the plan allows 3 production checks a day")
	why, err = look(w)
	require.NoError(t, err)
	assert.NotEmpty(t, why)
	assert.Equal(t, taskmodel.StatusReview, w.task.Status)
}

// While only the deploy is missing nothing moves and nothing is said, also at the last look.
// The look that the marker asks for closes the task.
func TestActivity_WaitsForProduction(t *testing.T) {
	w := newWorld()
	w.refuses = errx.Conflict("DEMO-1 cannot be closed yet").Wrap(release.ErrWaitsForDeploy)
	why, err := w.run(true)
	require.NoError(t, err)
	assert.Empty(t, why)
	assert.Empty(t, w.moves)
	assert.Empty(t, w.comments)
	w.refuses = nil
	_, err = w.run(false)
	require.NoError(t, err)
	assert.Equal(t, []string{taskmodel.StatusDone}, w.moves)
}

// A merge of a library, which no release brings, holds no production check of the app:
// they start once the app's merge is live, and the task closes after they passed.
func TestActivity_ALibraryMergeHoldsNoCheck(t *testing.T) {
	released := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	w := newWorld()
	w.library = []string{"acme/lib"}
	w.rec.TaskID = w.task.ID
	w.rec.Commits[0].ReleasedAt = released
	w.rec.PRs = append(w.rec.PRs, w.rec.PRs[0])
	w.rec.PRs[1].Repo, w.rec.PRs[1].MergeSHA = "acme/lib", "9999999"
	var told []time.Time
	a := &Activity{Records: w, Tasks: w, Rule: w, Said: w, Live: func(_ context.Context, _ bson.ObjectID, since time.Time) error {
		told = append(told, since)
		return nil
	}}
	w.refuses = errx.Conflict("DEMO-1 cannot be closed yet: scenario S1 was not checked")
	_, err := a.Run(context.Background(), Input{TenantID: "acme", TaskID: w.task.ID.Hex()})
	require.NoError(t, err)
	assert.Equal(t, []time.Time{released}, told, "started from the app's release")

	w.refuses = nil // the check passed
	_, err = a.Run(context.Background(), Input{TenantID: "acme", TaskID: w.task.ID.Hex()})
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusDone, w.task.Status)
}

func (w *world) Blocker(ctx context.Context, id bson.ObjectID, body string) error {
	return w.Comment(ctx, id, body)
}
