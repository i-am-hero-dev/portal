package web

import (
	"context"
	"net/url"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// questionTasks answers the reads of the questions page too.
type questionTasks struct {
	task.QuestionDesk // only the reads below are called
	listTasks
}

func (q *questionTasks) ListOpenQuestions(context.Context) ([]*taskmodel.Task, error) {
	return q.tasks, nil
}

func (q *questionTasks) SubtaskCounts(context.Context, []string) (map[string]taskmodel.SubtaskCount, error) {
	return nil, nil
}

func (q *questionTasks) ProjectStepCounts(context.Context, []string) (map[string]taskmodel.SubtaskCount, error) {
	return nil, nil
}

// Every page of tasks reads the working set once and without its long texts,
// the pages narrowed to open questions or to one link included.
func TestPages_ReadNoLongTexts(t *testing.T) {
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO", Name: "Demo"}
	parent := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: p.ID, Key: "DEMO-1", Title: "paint the door", Status: "todo"}
	child := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: p.ID, Key: "DEMO-2", Title: "buy paint", Status: "todo", ParentTaskID: &parent.ID}
	key := taskmodel.LinkKey("https://example.com/door")
	for _, path := range []string{
		"/all", "/next", "/today", "/contexts", "/all?q=paint", "/all?questions=open", "/all?link=" + url.QueryEscape(key),
	} {
		tasks := &questionTasks{listTasks: listTasks{fakeTasks: fakeTasks{tasks: []*taskmodel.Task{parent, child}}}}
		projects := fakeProjects{projects: []*projectmodel.Project{p}}
		g, err := gtd.New(tasks, projects, fakePerspectives{}, fakeHolds{}, zap.NewNop())
		require.NoError(t, err)
		in, err := inbox.New(fakeThoughts{}, tasks, zap.NewNop())
		require.NoError(t, err)
		h := New(g, tasks, projects, in, nil, zap.NewNop(), WithLinkQueries(&fakeLinks{key: key, tasks: tasks.tasks}))
		app := fiber.New()
		app.Use(func(c fiber.Ctx) error {
			c.SetContext(tenant.Set(c.Context(), "t1"))
			return c.Next()
		})
		h.RegisterRoutes(app)

		code, body := get(t, app, path)

		require.Equal(t, 200, code, "%s: %s", path, body)
		assert.Equal(t, [2]int{0, 1}, [2]int{tasks.full, tasks.light}, path)
		if path != "/contexts" && path != "/today" {
			assert.Contains(t, body, "DEMO-1", path)
			assert.Contains(t, body, "DEMO-2", path)
		}
	}
}
