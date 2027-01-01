package mergeclose

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/mocks"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
)

const squash = "9999999999999999999999999999999999999999"

// world is a task in review with one merged pull request, and all it is closed by.
type world struct {
	rec      *model.Delivery
	recErr   error
	task     *taskmodel.Task
	refuses  error // the rule
	gate     error // the task service
	faster   string
	moves    []string
	by       actor.Actor
	comments []string
	failSay  bool
	said     map[string]bool
	library  []string // repos that the project does not deploy
}

func (w *world) Find(context.Context, bson.ObjectID) (*model.Delivery, error) { return w.rec, w.recErr }

func (w *world) DeployedRepos(_ context.Context, _ bson.ObjectID, repos []string) ([]string, error) {
	out := slices.DeleteFunc(slices.Clone(repos), func(r string) bool { return slices.Contains(w.library, r) })
	if len(out) == 0 {
		return nil, nil // as the storage answers: nil for none
	}
	return out, nil
}

func (w *world) Get(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
	c := *w.task
	return &c, nil
}

func (w *world) MayCloseUnread(context.Context, *taskmodel.Task) error { return w.refuses }

func (w *world) MoveStatus(ctx context.Context, seen *taskmodel.Task, to string) (bool, error) {
	if w.faster != "" {
		w.task.Status = w.faster
	}
	if w.gate != nil || w.task.Status != seen.Status {
		return false, w.gate
	}
	w.by = actor.FromContext(ctx, "")
	w.task.Status, w.moves = to, append(w.moves, to)
	return true, nil
}

func (w *world) MoveFor(ctx context.Context, seen *taskmodel.Task, to, _ string, _ func(context.Context) (bool, error)) (bool, error) {
	return w.MoveStatus(ctx, seen, to)
}

func (w *world) Comment(_ context.Context, _ bson.ObjectID, body string) error {
	if w.failSay {
		return errors.New("db down")
	}
	w.comments = append(w.comments, body)
	return nil
}

func (w *world) Reserve(_ context.Context, _ bson.ObjectID, key string) (bool, error) {
	free := !w.said[key]
	w.said[key] = true
	return free, nil
}

func (w *world) Release(_ context.Context, _ bson.ObjectID, key string) error {
	delete(w.said, key)
	return nil
}

func newWorld() *world {
	return &world{
		task: &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: taskmodel.StatusReview}, said: map[string]bool{},
		rec: &model.Delivery{
			PRs:     []model.PR{{Repo: "acme/app", Number: 12, State: model.PRMerged, Base: "main", MergeSHA: squash}},
			Commits: []model.Commit{{Repo: "acme/app", SHA: squash, OnDefault: true}},
		},
	}
}

func (w *world) run(say bool) (string, error) {
	a := &Activity{Records: w, Tasks: w, Rule: w, Said: w}
	return a.Run(context.Background(), Input{TenantID: "acme", TaskID: w.task.ID.Hex(), Say: say})
}

func TestActivity_Closes(t *testing.T) {
	w := newWorld()
	why, err := w.run(false)
	require.NoError(t, err)
	assert.Empty(t, why)
	assert.Equal(t, []string{taskmodel.StatusDone}, w.moves)
	assert.Equal(t, actor.TypeSystem, w.by.Type, "every gate of an agent holds it")
	_, err = w.run(true)
	require.NoError(t, err)
	assert.Len(t, w.moves, 1, "a second look does nothing")
	assert.Empty(t, w.comments)
}

// Each of these ends the look without a word: closing is not for this workflow.
func TestActivity_LeavesAlone(t *testing.T) {
	for name, change := range map[string]func(w *world){
		"another pull request is open": func(w *world) {
			w.rec.PRs = append(w.rec.PRs, model.PR{Repo: "acme/web", Number: 12, State: model.PROpen})
		},
		"closed without a merge":     func(w *world) { w.rec.PRs[0].State = model.PRClosed },
		"no pull request":            func(w *world) { w.rec.PRs = nil },
		"no record":                  func(w *world) { w.rec, w.recErr = nil, delivery.ErrNotFound },
		"in progress":                func(w *world) { w.task.Status = taskmodel.StatusInProgress },
		"on hold":                    func(w *world) { w.task.Status = taskmodel.StatusHold },
		"closed":                     func(w *world) { w.task.Status = taskmodel.StatusDone },
		"a person sent it back then": func(w *world) { w.faster = taskmodel.StatusInProgress },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld()
			change(w)
			why, err := w.run(true)
			require.NoError(t, err)
			assert.Empty(t, why)
			assert.Empty(t, w.moves)
			assert.Empty(t, w.comments)
		})
	}
}

func TestActivity_SaysWhatIsLeftOnce(t *testing.T) {
	for name, refuse := range map[string]func(w *world, err error){
		"the rule": func(w *world, err error) { w.refuses = err },
		"a gate":   func(w *world, err error) { w.gate = err },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld()
			refuse(w, errx.Conflict("a question to the owner is open"))
			why, err := w.run(false)
			require.NoError(t, err)
			assert.Contains(t, why, "a question to the owner is open")
			assert.Empty(t, w.comments, "not before the last look")

			w.failSay = true
			_, err = w.run(true)
			require.Error(t, err)
			w.failSay = false
			for range 2 {
				_, err = w.run(true)
				require.NoError(t, err)
			}
			require.Len(t, w.comments, 1)
			assert.Contains(t, w.comments[0], "Merged: #12 of acme/app. No pull request is open, but the task stays open: ")
			assert.Contains(t, w.comments[0], "a question to the owner is open")
			assert.Empty(t, w.moves)
		})
	}
}

// What cannot be read is no reason to close, and none to say that something is left.
func TestActivity_AFailedReadIsTriedAgain(t *testing.T) {
	down := errors.New("db down")
	for name, change := range map[string]func(w *world){
		"record": func(w *world) { w.recErr = down }, "rule": func(w *world) { w.refuses = down }, "gate": func(w *world) { w.gate = down },
	} {
		w := newWorld()
		change(w)
		_, err := w.run(true)
		require.ErrorIs(t, err, down, name)
		assert.Empty(t, w.moves, name)
		assert.Empty(t, w.comments, name)
	}
}

// looked runs the workflow; answer gives what each look returns, by its number.
func looked(t *testing.T, during func(env *testsuite.TestWorkflowEnvironment, n int), answer func(n int) string) (says []bool, took time.Duration) {
	t.Helper()
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(func(context.Context, Input) (string, error) { return "", nil }, activity.RegisterOptions{Name: ActivityName})
	began := env.Now()
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(_ context.Context, in Input) (string, error) {
		says = append(says, in.Say)
		if during != nil {
			during(env, len(says))
		}
		return answer(len(says)), nil
	})
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: "acme", TaskID: "t"})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	return says, env.Now().Sub(began)
}

func TestWorkflow_LooksAgainThenSays(t *testing.T) {
	says, took := looked(t, nil, func(int) string { return "its tier is not known" })
	assert.Equal(t, []bool{false, false, false, true}, says)
	assert.GreaterOrEqual(t, took, 15*time.Minute)

	says, _ = looked(t, nil, func(n int) string {
		if n == 2 {
			return ""
		}
		return "its tier is not known"
	})
	assert.Equal(t, []bool{false, false}, says, "closed at the second look")
}

// A merge that comes while the last look goes on is looked at too.
func TestWorkflow_AMergeDuringTheLastLook(t *testing.T) {
	says, _ := looked(t, func(env *testsuite.TestWorkflowEnvironment, n int) {
		if n == 4 {
			env.SignalWorkflow(lookSignal, nil)
		}
	}, func(n int) string {
		if n > 4 {
			return ""
		}
		return "a question to the owner is open"
	})
	assert.Equal(t, []bool{false, false, false, true, false}, says)
}

func TestStarter_OneWorkflowPerTask(t *testing.T) {
	tc, id := &mocks.Client{}, bson.NewObjectID()
	tc.On("SignalWithStartWorkflow", mock.Anything, "mergeclose-"+id.Hex(), lookSignal, nil, mock.Anything, WorkflowName, Input{TenantID: "acme", TaskID: id.Hex()}).Return(nil, nil).Once()
	require.NoError(t, (&Starter{TC: tc, Queue: "q"}).Look(tenant.Set(t.Context(), "acme"), id))
	tc.On("SignalWithStartWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("down"))
	require.Error(t, (&Starter{TC: tc, Queue: "q"}).Look(tenant.Set(t.Context(), "acme"), id))
	tc.AssertExpectations(t)
}
