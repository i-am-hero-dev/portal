package tasks

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
)

// world is the findings store, the tasks and the tiers, in memory.
type world struct {
	waiting  []model.Finding
	linked   map[bson.ObjectID]string
	tried    []bson.ObjectID
	tasks    []*taskmodel.Task
	failOn   bson.ObjectID // Create of this finding fails
	lostOn   bson.ObjectID // Create of this finding stores the task, then fails
	seeded   []string
	noTier   bool // the set in force has no security
	lostTier bool // the tier leaves the set after the question
	// refuse: somebody else's run is newer, so the write is refused.
	refuse     bool
	lostAnswer bool // the seed is stored, its answer is lost
	beforeSeed func(*taskmodel.Task)
	tierErr    error // writing the tier fails
	gone       bool  // the project is deleted
	creating   int
}

func (w *world) Waiting(context.Context, int) ([]model.Finding, error) {
	var out []model.Finding
	for _, f := range w.waiting {
		if _, ok := w.linked[f.ID]; !ok {
			out = append(out, f)
		}
	}
	return out, nil
}
func (w *world) Linked(_ context.Context, id bson.ObjectID, key string) error {
	if _, ok := w.linked[id]; !ok {
		w.linked[id] = key
	}
	return nil
}
func (w *world) Tried(_ context.Context, id bson.ObjectID, _ time.Time) error {
	w.tried = append(w.tried, id)
	return nil
}
func (w *world) Create(_ context.Context, in *task.CreateInput) (*taskmodel.Task, error) {
	w.creating++
	if w.gone {
		return nil, project.ErrProjectNotFound
	}
	if *in.SecFinding == w.failOn {
		return nil, errors.New("the database is away")
	}
	t := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-" + string(rune('0'+len(w.tasks)+1)), Title: in.Title, Description: in.Description,
		Type: in.Type, Priority: in.Priority, SecFinding: in.SecFinding}
	w.tasks = append(w.tasks, t)
	if *in.SecFinding == w.lostOn {
		return nil, errx.Conflict("the answer was lost")
	}
	return t, nil
}
func (w *world) FindBySecFinding(_ context.Context, _, id bson.ObjectID) (*taskmodel.Task, error) {
	for _, t := range w.tasks {
		if *t.SecFinding == id {
			return t, nil
		}
	}
	return nil, task.ErrTaskNotFound
}
func (w *world) CanPredict(context.Context, *taskmodel.Task, string) (bool, error) {
	return !w.noTier, nil
}
func (w *world) RecordSeed(_ context.Context, t *taskmodel.Task, name string) (bool, error) {
	if w.beforeSeed != nil {
		w.beforeSeed(t)
	}
	if w.tierErr != nil {
		return false, w.tierErr
	}
	w.noTier = w.noTier || w.lostTier
	if w.noTier {
		return false, errx.Validation(`tier "security" is not in the set in force`)
	}
	if w.refuse {
		return false, nil
	}
	w.seeded = append(w.seeded, t.Key)
	if t.Tier == nil {
		t.Tier = &tasktier.Values{}
	}
	t.Tier.Predicted = name
	t.Tier.History = append(t.Tier.History, tasktier.Change{Kind: tasktier.KindPredicted, Reason: tasktier.SeedReason})
	if w.lostAnswer {
		w.lostAnswer = false
		return false, errors.New("the answer was lost")
	}
	return true, nil
}

func newWorld(found ...model.Finding) *world {
	return &world{waiting: found, linked: map[bson.ObjectID]string{}}
}

func (w *world) filer(log *zap.Logger) *Filer {
	return &Filer{Store: w, Tasks: w, Tiers: w, Log: log}
}

func found(rule, path string) model.Finding {
	return model.Finding{ID: bson.NewObjectID(), TenantID: "alice", ProjectID: bson.NewObjectID(), Repo: "acme/shop",
		SHA: "a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0", Rule: rule, Path: path, Line: 12}
}

func TestFile_EveryNewFindingGetsItsTask(t *testing.T) {
	secret, exec := found("secret", "app/config.go"), found("exec", "cmd/run.go")
	w := newWorld(secret, exec)
	filed, failed, err := w.filer(zap.NewNop()).FileWaiting(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []int{2, 0}, []int{filed, failed})
	require.Len(t, w.tasks, 2)
	assert.Equal(t, taskmodel.PriorityHigh, w.tasks[0].Priority)
	assert.Equal(t, taskmodel.PriorityMedium, w.tasks[1].Priority)
	for _, tk := range w.tasks {
		assert.Equal(t, taskmodel.TypeBug, tk.Type)
		assert.Contains(t, tk.Description, "acme/shop")
		assert.Contains(t, tk.Description, "`a1b2c3d4`")
		assert.Contains(t, tk.Description, "line 12")
		assert.Contains(t, tk.Description, "https://github.com/acme/shop/blob/a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0/")
		assert.Contains(t, tk.Description, "judge it")
	}
	assert.Equal(t, w.tasks[0].Key, w.linked[secret.ID])
	assert.Equal(t, []string{"DEMO-1", "DEMO-2"}, w.seeded, "the tier security")
}

// The store keeps only the masked path; the task links to the commit then, and no secret
// of the line or the name is in the task or the log.
func TestFile_TheTextOfTheLineIsNowhere(t *testing.T) {
	f := found("secret", "keys/***.pem")
	w := newWorld(f)
	core, logs := observer.New(zap.DebugLevel)
	w.failOn = f.ID // a failure logs too
	_, _, err := w.filer(zap.New(core)).FileWaiting(t.Context())
	require.NoError(t, err)
	w.failOn = bson.NilObjectID
	_, _, err = w.filer(zap.New(core)).FileWaiting(t.Context())
	require.NoError(t, err)
	require.Len(t, w.tasks, 1)
	d := w.tasks[0].Description + w.tasks[0].Title
	assert.Contains(t, d, "https://github.com/acme/shop/commit/a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0", "a hidden part of the path: the commit, not the line")
	assert.NotContains(t, d, "/blob/")
	for _, e := range logs.All() {
		for k, v := range e.ContextMap() {
			assert.NotContains(t, k+" "+e.Message+" "+strings.TrimSpace(toString(v)), "keys/", "the log has the finding's id only")
		}
	}
}

func toString(v any) string { s, _ := v.(string); return s }

// The task was stored, the answer lost: the next try finds it, also two tries at once.
func TestFile_ARestartMakesNoSecondTask(t *testing.T) {
	f := found("exec", "cmd/run.go")
	w := newWorld(f)
	w.lostOn = f.ID
	_, failed, err := w.filer(zap.NewNop()).FileWaiting(t.Context())
	require.NoError(t, err)
	assert.Zero(t, failed, "the refused create found the finding's task")
	_, _, err = w.filer(zap.NewNop()).FileWaiting(t.Context())
	require.NoError(t, err)
	assert.Len(t, w.tasks, 1)
	assert.Equal(t, w.tasks[0].Key, w.linked[f.ID])
}

func TestFile_OneFailureDoesNotStopTheOthers(t *testing.T) {
	first, second := found("exec", "a.go"), found("exec", "b.go")
	w := newWorld(first, second)
	w.failOn = first.ID
	filed, failed, err := w.filer(zap.NewNop()).FileWaiting(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []int{1, 1}, []int{filed, failed})
	assert.Equal(t, []bson.ObjectID{first.ID}, w.tried)
	assert.NotEmpty(t, w.linked[second.ID])
	w.failOn = bson.NilObjectID
	_, _, err = w.filer(zap.NewNop()).FileWaiting(t.Context())
	require.NoError(t, err)
	assert.NotEmpty(t, w.linked[first.ID])
	assert.Len(t, w.tasks, 2)
}

func TestFile_AProjectThatIsGoneStopsWaiting(t *testing.T) {
	f := found("exec", "a.go")
	w := newWorld(f)
	w.gone = true
	_, failed, err := w.filer(zap.NewNop()).FileWaiting(t.Context())
	require.NoError(t, err)
	assert.Zero(t, failed)
	_, waits := w.linked[f.ID]
	assert.True(t, waits, "linked to no task: it waits no more")
	assert.Empty(t, w.tasks)
}
