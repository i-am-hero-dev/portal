package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// stubPulls answers the same for every task.
type stubPulls struct {
	open   []task.OpenPull
	merged []task.OpenPull // not on production
	awaits bool
	err    error
}

func (p *stubPulls) ToDeploy(context.Context, bson.ObjectID) ([]task.OpenPull, error) {
	return p.merged, p.err
}

func (p *stubPulls) OpenPulls(_ context.Context, ids []bson.ObjectID) (map[bson.ObjectID][]task.OpenPull, error) {
	return map[bson.ObjectID][]task.OpenPull{ids[0]: p.open}, p.err
}

func (p *stubPulls) AwaitsDeploy(context.Context, bson.ObjectID) (bool, error) {
	return p.awaits, p.err
}

type startedChecks struct {
	n   int
	err error
}

func (s *startedChecks) Start(context.Context, string, string) (string, error) {
	s.n++
	return "run", s.err
}

// pullWorld is one stored task and the pull requests that the service reads for it.
type pullWorld struct {
	svc    *TaskService
	task   *taskmodel.Task
	pulls  *stubPulls
	checks *startedChecks
}

func newPullWorld(t *testing.T, status string) *pullWorld {
	t.Helper()
	w := &pullWorld{pulls: &stubPulls{}, checks: &startedChecks{}}
	w.task = &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: status, ProjectID: bson.NewObjectID()}
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { c := *w.task; return &c, nil },
		updateFn:   func(_ context.Context, t *taskmodel.Task) error { *w.task = *t; return nil },
	}
	w.svc, _ = newTestService(t, store, gateProject(w.task.ProjectID))
	w.svc.SetOpenPulls(w.pulls)
	w.svc.SetProdChecks(w.checks)
	return w
}

func (w *pullWorld) move(ctx context.Context, to string, confirmed bool) error {
	_, err := w.svc.Update(ctx, w.task.ID.Hex(), &task.UpdateInput{Status: &to, CloseWithOpenSubtasks: confirmed})
	return err
}

// Neither an agent nor iamhero itself closes a task with an open pull request, also
// when it confirms. Two with one number in two repos are both named.
func TestOpenPulls_OnlyAPersonCloses(t *testing.T) {
	two := []task.OpenPull{{Repo: "acme/app", Number: 12}, {Repo: "acme/web", Number: 12}}
	for name, ctx := range map[string]context.Context{
		"agent":  agentCtx(),
		"system": actor.Set(testCtx(), actor.Actor{ID: "auto-merge", Type: actor.TypeSystem, Name: "auto-merge"}),
	} {
		t.Run(name, func(t *testing.T) {
			w := newPullWorld(t, taskmodel.StatusReview)
			w.pulls.open = two
			err := w.move(ctx, taskmodel.StatusDone, true)
			assert.Equal(t, 403, errx.HTTPStatus(err))
			require.ErrorContains(t, err, "pull request #12 of acme/app, #12 of acme/web is not merged")
			assert.Equal(t, taskmodel.StatusReview, w.task.Status)

			w.pulls.open, w.pulls.err = nil, errors.New("db down")
			require.Error(t, w.move(ctx, taskmodel.StatusDone, true), "not knowing is no proof that there is none")

			w.pulls.err, w.pulls.merged = nil, two[:1]
			err = w.move(ctx, taskmodel.StatusDone, true)
			assert.Equal(t, 403, errx.HTTPStatus(err))
			require.ErrorContains(t, err, "#12 of acme/app is merged and not on production yet", "also when the ok comes after the merge")

			w.pulls.merged = nil
			require.NoError(t, w.move(ctx, taskmodel.StatusDone, false), "on production, or closed without a merge")
		})
	}
}

func TestOpenPulls_APersonIsAskedFirst(t *testing.T) {
	w := newPullWorld(t, taskmodel.StatusReview)
	w.pulls.open = []task.OpenPull{{Repo: "acme/app", Number: 12}}
	err := w.move(testCtx(), taskmodel.StatusDone, false)
	var open *task.OpenSubtasksError
	require.ErrorAs(t, err, &open)
	assert.Equal(t, 409, errx.HTTPStatus(err))
	assert.Equal(t, "not merged yet: pull request #12 of acme/app", err.Error())
	assert.Equal(t, taskmodel.StatusReview, w.task.Status)
	require.NoError(t, w.move(testCtx(), taskmodel.StatusDone, true))
	assert.Equal(t, taskmodel.StatusDone, w.task.Status)

	w = newPullWorld(t, taskmodel.StatusReview)
	w.pulls.err = errors.New("db down")
	require.ErrorContains(t, w.move(testCtx(), taskmodel.StatusDone, false), "db down", "not knowing is no \"none is open\"")
	assert.Equal(t, taskmodel.StatusReview, w.task.Status)
	require.NoError(t, w.move(testCtx(), taskmodel.StatusDone, true), "who confirms closes all the same")
}

const prodText = "@prod\nScenario: up\n  Then GET https://example.com/up\n  And expect status 200"

func (w *pullWorld) withProd() {
	w.task.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "prod", Text: prodText}}
}

// The hand-over starts the production checks of a task whose code went straight to
// the default branch, and of one without code. With a pull request the deploy does.
func TestProdChecks_WaitForTheMerge(t *testing.T) {
	for name, tc := range map[string]struct {
		pulls stubPulls
		want  int
	}{
		"no pull request":         {stubPulls{}, 1},
		"not on production":       {stubPulls{awaits: true}, 0},
		"nobody knows whether so": {stubPulls{err: errors.New("db down")}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPullWorld(t, taskmodel.StatusInProgress)
			w.withProd()
			*w.pulls = tc.pulls
			require.NoError(t, w.move(agentCtx(), taskmodel.StatusReview, false))
			assert.Equal(t, tc.want, w.checks.n)
		})
	}
}

func TestProdChecksLive(t *testing.T) {
	live := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		status  string
		checked time.Time // zero = never
		want    int
	}{
		"never checked":                {taskmodel.StatusReview, time.Time{}, 1},
		"checked before it was live":   {taskmodel.StatusReview, live.Add(-time.Minute), 1},
		"the marker came once more":    {taskmodel.StatusReview, live.Add(time.Minute), 0},
		"the task went back to work":   {taskmodel.StatusInProgress, time.Time{}, 0},
		"a person closed it meanwhile": {taskmodel.StatusDone, time.Time{}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPullWorld(t, tc.status)
			w.withProd()
			if !tc.checked.IsZero() {
				w.task.ProdChecks = []taskmodel.ProdCheck{{ScenarioID: "S1", URL: "https://example.com/up", Pass: true, At: tc.checked}}
			}
			require.NoError(t, w.svc.ProdChecksLive(testCtx(), w.task.ID, live))
			assert.Equal(t, tc.want, w.checks.n)
		})
	}

	w := newPullWorld(t, taskmodel.StatusReview)
	require.NoError(t, w.svc.ProdChecksLive(testCtx(), w.task.ID, live))
	assert.Zero(t, w.checks.n, "no production scenario")
	w.withProd()
	w.checks.err = errors.New("no temporal")
	require.Error(t, w.svc.ProdChecksLive(testCtx(), w.task.ID, live), "the marker is told, so it can come again")
}
