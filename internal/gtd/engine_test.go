package gtd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

var now = time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

type world struct {
	tasks    []*taskmodel.Task
	projects []*projectmodel.Project
	n        int64
}

func (w *world) project(typ, status string) *projectmodel.Project {
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "P", Type: typ, Status: status}
	w.projects = append(w.projects, p)
	return p
}

func (w *world) task(p *projectmodel.Project, key string, opts ...func(*taskmodel.Task)) *taskmodel.Task {
	w.n++
	t := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: p.ID, Key: key, Title: key, Number: w.n, Status: "todo", Priority: "medium"}
	for _, o := range opts {
		o(t)
	}
	w.tasks = append(w.tasks, t)
	return t
}

func (w *world) keys(f Filter) []string {
	tasks := NewIndex(w.tasks, w.projects, now).Apply(f)
	out := make([]string, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, t.Key)
	}
	return out
}

func at(d time.Time) func(*taskmodel.Task)  { return func(t *taskmodel.Task) { t.DeferUntil = &d } }
func due(d time.Time) func(*taskmodel.Task) { return func(t *taskmodel.Task) { t.DueAt = &d } }
func done(t *taskmodel.Task)                { t.Status = "done" }
func flagged(t *taskmodel.Task)             { t.Flagged = true }
func child(p *taskmodel.Task) func(*taskmodel.Task) {
	return func(t *taskmodel.Task) { t.ParentTaskID = &p.ID }
}

func dependsOn(d *taskmodel.Task) func(*taskmodel.Task) {
	return func(t *taskmodel.Task) { t.DependsOn = append(t.DependsOn, d.ID) }
}

func tag(k string) func(*taskmodel.Task) {
	return func(t *taskmodel.Task) { t.Tags = append(t.Tags, taskmodel.TagPair{Key: k}) }
}

func TestAvailable_Rules(t *testing.T) {
	w := &world{}
	p := w.project("", "")
	w.task(p, "PLAIN")
	w.task(p, "DEFERRED", at(now.Add(time.Hour)))
	w.task(p, "DEFER-PASSED", at(now.Add(-time.Hour)))
	w.task(p, "DONE", done)
	blocker := w.task(p, "BLOCKER")
	w.task(p, "WAITING", dependsOn(blocker))
	doneDep := w.task(p, "DONE-DEP", done)
	w.task(p, "UNBLOCKED", dependsOn(doneDep))
	parent := w.task(p, "PARENT")
	w.task(p, "SUB", child(parent))

	hold := w.project("", projectmodel.StatusOnHold)
	w.task(hold, "SOMEDAY")

	assert.ElementsMatch(t, []string{"PLAIN", "DEFER-PASSED", "BLOCKER", "UNBLOCKED", "SUB"}, w.keys(Filter{View: ViewAvailable}))
}

func TestAvailable_SequentialProject(t *testing.T) {
	w := &world{}
	p := w.project(projectmodel.TypeSequential, "")
	w.task(p, "STEP-1", done)
	step2 := w.task(p, "STEP-2")
	w.task(p, "STEP-2a", child(step2))
	w.task(p, "STEP-3")
	assert.Equal(t, []string{"STEP-2a"}, w.keys(Filter{View: ViewAvailable}), "only the first open step; its subtask is the action")
}

func TestAvailable_DependencyMissingFromWorkingSetIsDone(t *testing.T) {
	w := &world{}
	p := w.project("", "")
	gone := &taskmodel.Task{ID: bson.NewObjectID()} // not in the working set: completed long ago or deleted
	w.task(p, "FREE", dependsOn(gone))
	assert.Equal(t, []string{"FREE"}, w.keys(Filter{View: ViewAvailable}))
}

func TestViews_DatesFlagsTags(t *testing.T) {
	w := &world{}
	p := w.project("", "")
	w.task(p, "OVERDUE", due(now.Add(-48*time.Hour)))
	w.task(p, "TONIGHT", due(now.Add(6*time.Hour)))
	w.task(p, "IN-3-DAYS", due(now.AddDate(0, 0, 3)))
	w.task(p, "IN-30-DAYS", due(now.AddDate(0, 0, 30)))
	w.task(p, "FLAG", flagged, tag("home"))
	w.task(p, "FLAG-DEFERRED", flagged, at(now.AddDate(0, 0, 1)))
	w.task(p, "CLOSED", done, due(now.Add(-time.Hour)))

	assert.Equal(t, []string{"OVERDUE"}, w.keys(Filter{View: ViewOverdue}))
	assert.Equal(t, []string{"FLAG", "OVERDUE", "TONIGHT"}, w.keys(Filter{View: ViewToday}), "flagged first, then by due")
	assert.Equal(t, []string{"OVERDUE", "TONIGHT", "IN-3-DAYS"}, w.keys(Filter{View: ViewDueSoon}))
	assert.ElementsMatch(t, []string{"FLAG", "FLAG-DEFERRED"}, w.keys(Filter{View: ViewFlagged}))
	assert.Equal(t, []string{"FLAG"}, w.keys(Filter{View: ViewAvailable, Tag: "@Home"}))
	assert.Equal(t, []string{"CLOSED"}, w.keys(Filter{View: ViewCompleted}))
	assert.Equal(t, []string{"TONIGHT"}, w.keys(Filter{View: ViewAll, Search: "tonight"}))
}

func TestCounts(t *testing.T) {
	w := &world{}
	p := w.project("", "")
	w.task(p, "A", tag("home"))
	w.task(p, "B", tag("home"), at(now.AddDate(0, 0, 2)))
	w.task(p, "C", tag("office"), flagged)
	idx := NewIndex(w.tasks, w.projects, now)
	assert.Equal(t, 2, idx.Counts()[ViewAvailable])
	assert.Equal(t, 1, idx.Counts()[ViewFlagged])
	assert.Equal(t, map[string]int{"home": 1, "office": 1}, idx.TagCounts())
}

func TestAvailable_UnclaimedFilter(t *testing.T) {
	w := &world{}
	p := w.project("", "")
	held := w.task(p, "HELD")
	held.Claim = &taskmodel.Claim{ActorID: "a", ExpiresAt: now.Add(time.Minute)}
	stale := w.task(p, "STALE")
	stale.Claim = &taskmodel.Claim{ActorID: "a", ExpiresAt: now.Add(-time.Minute)}
	w.task(p, "FREE")
	assert.ElementsMatch(t, []string{"HELD", "STALE", "FREE"}, w.keys(Filter{View: ViewAvailable}), "people still see claimed work")
	assert.ElementsMatch(t, []string{"STALE", "FREE"}, w.keys(Filter{View: ViewAvailable, Unclaimed: true}))
}

func TestIsOverdue_DateOnlyLastsAllDay(t *testing.T) {
	today := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	assert.False(t, IsOverdue(&today, now), "due today (date only) is not overdue at noon")
	yesterday := today.AddDate(0, 0, -1)
	assert.True(t, IsOverdue(&yesterday, now))
	morning := time.Date(2026, 11, 25, 9, 30, 0, 0, time.UTC)
	assert.True(t, IsOverdue(&morning, now), "a due time earlier today has passed")
	assert.False(t, IsOverdue(nil, now))
}

func assignedTo(id string) func(*taskmodel.Task) {
	return func(t *taskmodel.Task) { t.AssigneeID = &id }
}

// A task assigned to another member is not my next action; unassigned and
// my own tasks are. Other views still show it, and a token (no viewer)
// hides nothing.
func TestAvailable_HidesTasksAssignedToOthers(t *testing.T) {
	w := &world{}
	p := w.project("parallel", "active")
	w.task(p, "free")
	w.task(p, "mine", assignedTo("me"))
	w.task(p, "theirs", assignedTo("you"))

	idx := NewIndex(w.tasks, w.projects, now).WithViewer("me")
	keys := func(f Filter) []string {
		applied := idx.Apply(f)
		out := make([]string, 0, len(applied))
		for _, t := range applied {
			out = append(out, t.Key)
		}
		return out
	}
	assert.ElementsMatch(t, []string{"free", "mine"}, keys(Filter{View: ViewAvailable}))
	assert.ElementsMatch(t, []string{"free", "mine", "theirs"}, keys(Filter{View: ViewAll}), "the all view keeps it")
	assert.Equal(t, []string{"mine"}, keys(Filter{View: ViewAll, Mine: true}))

	assert.ElementsMatch(t, []string{"free", "mine", "theirs"}, w.keys(Filter{View: ViewAvailable}), "no viewer: nothing is someone else's")
	assert.Empty(t, w.keys(Filter{View: ViewAll, Mine: true}), "mine without a viewer selects nothing")
	assert.True(t, idx.HasAssignees())
}
