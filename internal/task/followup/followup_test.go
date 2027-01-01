package followup

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// mem keeps the tasks that the service creates, as task.Service would.
type mem struct {
	mu          sync.Mutex
	tasks       []*model.Task
	taken       func(*model.Task) // changes a task between the search and the write
	find, write error
}

func (m *mem) ListByLink(_ context.Context, key string) ([]*model.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*model.Task
	for _, t := range m.tasks {
		if model.LinkKey(t.Links[0].URL) == key {
			cp := *t
			out = append(out, &cp)
		}
	}
	return out, m.find
}

func (m *mem) ListByFiledPoints(_ context.Context, keys []string) ([]*model.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*model.Task
	for _, t := range slices.Backward(m.tasks) {
		if slices.ContainsFunc(keys, func(key string) bool { return slices.Contains(t.FiledPoints, key) }) {
			cp := *t
			out = append(out, &cp)
		}
	}
	return out, m.find
}

func (m *mem) Create(ctx context.Context, in *task.CreateInput) (*model.Task, error) {
	if m.write != nil {
		return nil, m.write
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	who := actor.FromContext(ctx, "tenant")
	pid, err := bson.ObjectIDFromHex(in.ProjectID)
	t := &model.Task{
		ID: bson.NewObjectID(), Key: "DEMO-" + string(rune('5'+len(m.tasks))), ProjectID: pid, Status: model.StatusTodo,
		ParentTaskID: parentOf(in), Title: in.Title, Description: in.Description, Type: in.Type, Priority: in.Priority, Links: in.Links, FiledPoints: in.Code.FiledPoints,
		CreatedBy: &model.Creator{ID: who.ID, Type: string(who.Type), Name: who.Name},
	}
	m.tasks = append(m.tasks, t)
	return t, err
}

func parentOf(in *task.CreateInput) *bson.ObjectID {
	id, err := bson.ObjectIDFromHex(in.ParentTaskID)
	if err != nil {
		return nil
	}
	return &id
}

func (m *mem) GetByID(_ context.Context, id string) (*model.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tasks {
		if t.ID.Hex() == id {
			if m.taken != nil {
				m.taken(t)
			}
			return t, nil
		}
	}
	return nil, task.ErrTaskNotFound
}

func (m *mem) Update(_ context.Context, id string, in *task.UpdateInput) (*model.Task, error) {
	if m.write != nil {
		return nil, m.write
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tasks {
		if t.ID.Hex() == id {
			t.Description = *in.Description
			t.AddFiledPoints(in.FiledPoints)
			return t, nil
		}
	}
	return nil, task.ErrTaskNotFound
}

var (
	typo   = model.ReviewPoint{Severity: model.SeverityNit, Where: "a.go:1", What: "a typo\n# in a comment", Fix: "correct it"}
	noTest = model.ReviewPoint{Likelihood: "now", Severity: model.SeverityShould, What: "no test for the empty list"}
)

// free is a lock nobody else holds.
type free struct{}

func (free) Do(ctx context.Context, _ string, work func(context.Context) error) error {
	return work(ctx)
}

func reviewed() *model.Task {
	return &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", ProjectID: bson.NewObjectID(), Title: strings.Repeat("я", 200)}
}

func file(t *testing.T, m *mem, src *model.Task, points ...model.ReviewPoint) string {
	t.Helper()
	key, err := New(m, m, free{}, "https://hub.test/").File(context.Background(), src, "a1b2c3d4", points)
	require.NoError(t, err)
	return key
}

func TestFile_CollectsTheFindingsOfOneTaskInOne(t *testing.T) {
	m, src := &mem{}, reviewed()
	assert.Equal(t, "DEMO-5", file(t, m, src, typo))
	got := m.tasks[0]
	assert.Equal(t, model.PriorityLow, got.Priority)
	assert.Equal(t, src.ProjectID, got.ProjectID)
	assert.Equal(t, "https://hub.test/t/DEMO-1", got.Links[0].URL)
	assert.Len(t, []rune(got.Title), 200)
	assert.Equal(t, string(actor.TypeSystem), got.CreatedBy.Type)
	assert.Contains(t, got.Description, "**From a review of commit a1b2c3d4**\n- [nit] a.go:1: a typo # in a comment → correct it")

	assert.Equal(t, "DEMO-5", file(t, m, src, typo, noTest))
	assert.Len(t, m.tasks, 1)
	assert.Equal(t, 1, strings.Count(got.Description, "a typo"), "it has that one already")
	assert.Equal(t, 1, strings.Count(got.Description, "no test for the empty list"))
	before := got.Description
	assert.Equal(t, "DEMO-5", file(t, m, src, noTest, typo), "a verdict that is posted again")
	assert.Equal(t, before, got.Description)

	other := reviewed()
	other.Key = "DEMO-2"
	assert.Equal(t, "DEMO-6", file(t, m, other, typo), "another task has its own")
}

// Under the reviewed task it would keep that one open; under a closed parent nobody
// would find it.
func TestFile_StandsBesideTheTask(t *testing.T) {
	for name, tc := range map[string]struct {
		epic *model.Task
		want bool
	}{
		"an open parent":   {&model.Task{Status: model.StatusInProgress}, true},
		"a closed parent":  {&model.Task{Status: model.StatusDone}, false},
		"a parent is gone": {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			m, src, parent := &mem{}, reviewed(), bson.NewObjectID()
			src.ParentTaskID = &parent
			if tc.epic != nil {
				tc.epic.ID, tc.epic.Links = parent, []model.Link{{URL: "https://hub.test/none"}}
				m.tasks = append(m.tasks, tc.epic)
			}
			file(t, m, src, typo)
			got := m.tasks[len(m.tasks)-1]
			if tc.want {
				require.NotNil(t, got.ParentTaskID)
				assert.Equal(t, parent, *got.ParentTaskID)
				return
			}
			assert.Nil(t, got.ParentTaskID)
		})
	}
	m := &mem{}
	file(t, m, reviewed(), typo)
	assert.Nil(t, m.tasks[0].ParentTaskID, "the task has no parent")
	assert.Empty(t, m.tasks[0].DependsOn, "it waits for nothing")
}

func TestFile_ATaskThatIsNotFreeGetsNoMore(t *testing.T) {
	for name, change := range map[string]func(*model.Task){
		"it is cancelled":     func(t *model.Task) { t.Status = model.StatusCancelled },
		"it is done":          func(t *model.Task) { t.Status = model.StatusDone },
		"a person made it":    func(t *model.Task) { t.CreatedBy = &model.Creator{ID: creatorID, Type: string(actor.TypeUser)} },
		"another system task": func(t *model.Task) { t.CreatedBy.ID = "repeat" },
		"it is old":           func(t *model.Task) { t.CreatedBy = nil },
		"another project":     func(t *model.Task) { t.ProjectID = bson.NewObjectID() },
	} {
		t.Run(name, func(t *testing.T) {
			m, src := &mem{}, reviewed()
			file(t, m, src, typo)
			change(m.tasks[0])
			assert.Equal(t, "DEMO-6", file(t, m, src, noTest))
			assert.NotContains(t, m.tasks[0].Description, "no test")
			assert.Contains(t, m.tasks[1].Description, "no test")
		})
	}
	m, src := &mem{}, reviewed()
	file(t, m, src, typo)
	m.taken = func(t *model.Task) { t.Status = model.StatusDone }
	assert.Equal(t, "DEMO-6", file(t, m, src, noTest), "closed between the search and the write")
}

func TestFile_AnOpenCollectorGetsTheNextFindings(t *testing.T) {
	for name, change := range map[string]func(*model.Task){
		"on hold":     func(t *model.Task) { t.PutOnHold() },
		"in progress": func(t *model.Task) { t.Status = model.StatusInProgress },
		"in review":   func(t *model.Task) { t.Status = model.StatusReview },
		"claimed":     func(t *model.Task) { t.Claim = &model.Claim{ActorID: "s", ExpiresAt: utc.Now().Add(time.Hour)} },
	} {
		t.Run(name, func(t *testing.T) {
			m, src := &mem{}, reviewed()
			first := file(t, m, src, typo)
			change(m.tasks[0])
			assert.Equal(t, first, file(t, m, src, noTest))
			require.Len(t, m.tasks, 1)
			assert.Contains(t, m.tasks[0].Description, "no test")
		})
	}
}

func TestFile_AnErrorNamesNoTask(t *testing.T) {
	m, src := &mem{}, reviewed()
	file(t, m, src, typo)
	for _, broken := range []*mem{{find: errors.New("down")}, {write: errors.New("down")}, {tasks: m.tasks, write: errors.New("down")}} {
		key, err := New(broken, broken, free{}, "https://hub.test").File(context.Background(), src, "", []model.ReviewPoint{noTest})
		require.ErrorContains(t, err, "down")
		assert.Empty(t, key)
	}
}

func TestFile_AFindingNamedTwiceIsKeptOnce(t *testing.T) {
	m, src := &mem{}, reviewed()
	spaced := typo
	spaced.What = "a typo  # in a comment"
	file(t, m, src, typo, spaced)
	assert.Equal(t, 1, strings.Count(m.tasks[0].Description, "a typo"), "in a new task")
	file(t, m, src, noTest, typo, noTest)
	assert.Equal(t, 1, strings.Count(m.tasks[0].Description, "no test"), "added to it")
	assert.Equal(t, 1, strings.Count(m.tasks[0].Description, "a typo"))
}
