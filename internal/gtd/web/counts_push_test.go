package web

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/live"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// movingTasks is a task store the test changes while a stream is open.
type movingTasks struct {
	fakeTasks
	mu sync.Mutex
}

func (m *movingTasks) WorkingSetSlim(context.Context, time.Time) ([]*taskmodel.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*taskmodel.Task, len(m.tasks))
	for i, t := range m.tasks {
		c := *t
		out[i] = &c
	}
	return out, nil
}

func (m *movingTasks) set(f func(tasks []*taskmodel.Task)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f(m.tasks)
}

// pushedCounts runs the real hub, stream handler and CountsJSON over tasks,
// calls act once the stream is open, waits, and returns the "counts" events
// the stream wrote, decoded.
func pushedCounts(t *testing.T, tasks *movingTasks, pid bson.ObjectID, act func(hub *live.Hub), wait time.Duration) []NavCounts {
	t.Helper()
	projects := fakeProjects{projects: []*projectmodel.Project{{ID: pid, Key: "A", Name: "A", CreatedAt: utc.Now()}}}
	g, err := gtd.New(tasks, projects, fakePerspectives{}, fakeHolds{}, zap.NewNop())
	require.NoError(t, err)
	in, err := inbox.New(fakeThoughts{inbox: []*thoughtmodel.Thought{{}}}, tasks, zap.NewNop())
	require.NoError(t, err)
	h := New(g, tasks, projects, in, nil, zap.NewNop())
	hub := live.NewHub(0, 0, nil)
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "t1"))
		return c.Next()
	})
	live.NewHandler(hub, nil).WithCounts(h.CountsJSON).RegisterRoutes(app)

	go func() {
		time.Sleep(150 * time.Millisecond) // the stream is open and has sent its first counts
		act(hub)
		time.Sleep(wait)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = hub.Close(ctx)
	}()
	resp, err := app.Test(httptest.NewRequest("GET", "/events/stream", nil), fiber.TestConfig{Timeout: 30 * time.Second})
	require.NoError(t, err)
	var out []NavCounts
	event := ""
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "event: "); ok {
			event = v
		}
		if v, ok := strings.CutPrefix(line, "data: "); ok && event == "counts" {
			var n NavCounts
			require.NoError(t, json.Unmarshal([]byte(v), &n))
			out = append(out, n)
			event = ""
		}
	}
	return out
}

// An agent moves a task to done: one counts message follows with the new
// numbers, and no sidebar request is involved.
func TestStream_TaskDonePushesNewCounts(t *testing.T) {
	pid := bson.NewObjectID()
	tasks := &movingTasks{fakeTasks: fakeTasks{tasks: []*taskmodel.Task{
		{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-1", Status: "todo", Flagged: true},
		{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-2", Status: "todo"},
	}}}
	got := pushedCounts(t, tasks, pid, func(hub *live.Hub) {
		tasks.set(func(ts []*taskmodel.Task) { ts[0].Status = "done"; ts[0].CompletedAt = ptr(utc.Now()) })
		hub.Publish("t1", live.Message{Event: live.EventGTDChanged})
	}, 700*time.Millisecond)
	require.Len(t, got, 2, "one message on open, one for the change")
	assert.Equal(t, 2, got[0].Next)
	assert.Equal(t, 1, got[0].Flagged)
	assert.Equal(t, 1, got[1].Next)
	assert.Equal(t, 0, got[1].Flagged)
	assert.Equal(t, 1, got[1].Projects[tasks.tasks[0].ProjectID.Hex()].Percent/50, "the project row's progress moved with it")
}

// A due date passing changes overdue with no write and no request: the
// stream recounts at the due time.
func TestStream_DueDatePassingPushesOverdue(t *testing.T) {
	pid := bson.NewObjectID()
	due := utc.Now().Add(700 * time.Millisecond)
	tasks := &movingTasks{fakeTasks: fakeTasks{tasks: []*taskmodel.Task{
		{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-1", Status: "todo", DueAt: &due},
	}}}
	got := pushedCounts(t, tasks, pid, func(*live.Hub) {}, 2000*time.Millisecond)
	require.GreaterOrEqual(t, len(got), 2, "a push at the due time")
	assert.Equal(t, 0, got[0].Overdue)
	assert.Equal(t, 1, got[len(got)-1].Overdue)
}

// The context rows and project progress come with the counts, and the shape
// changes when a project or context appears.
func TestCountsJSON_ContextsAndProjectsAndShape(t *testing.T) {
	pid := bson.NewObjectID()
	tasks := &movingTasks{fakeTasks: fakeTasks{tasks: []*taskmodel.Task{
		{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-1", Status: "todo", Tags: []taskmodel.TagPair{{Key: "home"}}},
	}}}
	got := pushedCounts(t, tasks, pid, func(*live.Hub) {}, 100*time.Millisecond)
	require.NotEmpty(t, got)
	assert.Equal(t, map[string]int{"home": 1}, got[0].Contexts)
	assert.Contains(t, got[0].Projects, pid.Hex())
	assert.NotEmpty(t, got[0].Shape)
}

func ptr[T any](v T) *T { return &v }

// The pushed numbers say when they were taken.
func TestCountsJSON_CarriesTheTimeItWasTaken(t *testing.T) {
	pid := bson.NewObjectID()
	tasks := &movingTasks{fakeTasks: fakeTasks{tasks: []*taskmodel.Task{{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-1", Status: "todo"}}}}
	before := utc.Now().UnixMilli()
	got := pushedCounts(t, tasks, pid, func(*live.Hub) {}, 100*time.Millisecond)
	require.NotEmpty(t, got)
	assert.GreaterOrEqual(t, got[0].At, before)
	assert.LessOrEqual(t, got[0].At, utc.Now().UnixMilli())
}
