package web

import (
	"context"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// rowReads tells when the rows of a list are being filled.
type rowReads struct {
	questionTasks
	started chan struct{}
}

func (r *rowReads) SubtaskCounts(context.Context, []string) (map[string]taskmodel.SubtaskCount, error) {
	close(r.started)
	return nil, nil
}

// waitingTiers answers only once the rows are being filled, or gives up.
type waitingTiers struct {
	fakeTiers
	rows    chan struct{}
	inTime  bool
	calls   []string
	maxWait time.Duration
}

func (w *waitingTiers) TaskViews(ctx context.Context, tasks []*taskmodel.Task) ([]tasktier.TaskView, error) {
	w.calls = append(w.calls, "tasks")
	select {
	case <-w.rows:
		w.inTime = true
	case <-time.After(w.maxWait):
	}
	return w.fakeTiers.TaskViews(ctx, tasks)
}

func (w *waitingTiers) ProjectTierNames(context.Context, []bson.ObjectID) ([]string, []bson.ObjectID, error) {
	w.calls = append(w.calls, "projects")
	return []string{"fix", "contract"}, nil, nil
}

func parallelPage(t *testing.T, target string, maxWait time.Duration) (tiers *waitingTiers, body string) {
	t.Helper()
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO", Name: "Demo"}
	a := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: p.ID, Key: "DEMO-1", Title: "paint the door", Status: "todo"}
	b := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: p.ID, Key: "DEMO-2", Title: "buy paint", Status: "todo"}
	tasks := &rowReads{started: make(chan struct{})}
	tasks.tasks = []*taskmodel.Task{a, b}
	tiers = &waitingTiers{rows: tasks.started, maxWait: maxWait, fakeTiers: fakeTiers{
		a.ID: tierView(true, true, "fix"), b.ID: tierView(true, true, "contract"),
	}}
	projects := fakeProjects{projects: []*projectmodel.Project{p}}
	g, err := gtd.New(tasks, projects, fakePerspectives{}, fakeHolds{}, zap.NewNop())
	require.NoError(t, err)
	in, err := inbox.New(fakeThoughts{}, tasks, zap.NewNop())
	require.NoError(t, err)
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "t1"))
		return c.Next()
	})
	New(g, tasks, projects, in, nil, zap.NewNop(), WithTierViews(tiers)).RegisterRoutes(app)
	code, body := get(t, app, target)
	require.Equal(t, 200, code, body)
	return tiers, body
}

// Without a tier filter the rows are filled while the tiers are read. With one
// they come after it, narrowed.
func TestListPage_RowsDoNotWaitForTheTiers(t *testing.T) {
	tiers, body := parallelPage(t, "/all", 10*time.Second)
	assert.True(t, tiers.inTime, "the rows waited for the tiers")
	assert.Contains(t, body, "DEMO-1")
	assert.Contains(t, body, "DEMO-2")

	tiers, body = parallelPage(t, "/all?tier=fix", 10*time.Millisecond)
	assert.False(t, tiers.inTime)
	assert.Contains(t, body, "DEMO-1")
	assert.NotContains(t, body, "DEMO-2")
}

// The projects are read as one batch first, so that the tasks find theirs in it.
func TestTierIndex_NamesAreReadBeforeTheTasks(t *testing.T) {
	tiers, _ := parallelPage(t, "/all", 10*time.Second)
	assert.Equal(t, []string{"projects", "tasks"}, tiers.calls)
}

// besideSteps answers the counts of the steps only once the rows are being filled.
type besideSteps struct {
	rowReads
	asked  []string
	inTime bool
}

func (b *besideSteps) ProjectStepCounts(_ context.Context, ids []string) (map[string]taskmodel.SubtaskCount, error) {
	b.asked = ids
	select {
	case <-b.started:
		b.inTime = true
	case <-time.After(10 * time.Second):
	}
	return map[string]taskmodel.SubtaskCount{ids[0]: {Done: 2, Total: 5}}, nil
}

// The steps are counted beside the rows, for the listed sequential projects only.
func TestTaskGroups_StepsDoNotWaitForTheRows(t *testing.T) {
	project := func(key, kind string) *projectmodel.Project {
		return &projectmodel.Project{ID: bson.NewObjectID(), Key: key, Name: key, Type: kind}
	}
	inOrder, free, empty := project("DEMO", projectmodel.TypeSequential), project("MOCK", projectmodel.TypeParallel), project("NONE", projectmodel.TypeSequential)
	projects := []*projectmodel.Project{inOrder, free, empty}
	list := []*taskmodel.Task{
		{ID: bson.NewObjectID(), ProjectID: inOrder.ID, Key: "DEMO-1", Status: "todo"},
		{ID: bson.NewObjectID(), ProjectID: free.ID, Key: "MOCK-1", Status: "todo"},
		{ID: bson.NewObjectID(), Key: "", Status: "todo"},
	}
	tasks := &besideSteps{rowReads: rowReads{started: make(chan struct{})}}
	h := &Handler{tasks: tasks, log: zap.NewNop()}
	groups := h.taskGroups(t.Context(), list, &gtd.Snapshot{Index: gtd.NewIndex(list, projects, utc.Now()), Projects: projects})
	assert.True(t, tasks.inTime, "the steps were not counted beside the rows")
	assert.Equal(t, []string{inOrder.ID.Hex()}, tasks.asked)
	steps := map[string][2]int64{}
	for i := range groups {
		steps[groups[i].ProjectKey] = [2]int64{int64(groups[i].StepDone), int64(groups[i].StepTotal)}
	}
	assert.Equal(t, map[string][2]int64{"DEMO": {2, 5}, "MOCK": {}, "": {}}, steps)
}
