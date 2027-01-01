package web

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/gtd"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

func renderWaits(t *testing.T, rows []OwnerWait) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, reviewWaits(rows).Render(context.Background(), &buf))
	return buf.String()
}

// S2: nothing waits, nothing is shown: no section and no help button. The block can
// appear later, because the page refreshes all its blocks together.
func TestReviewWaits_NoRowsNoBlock(t *testing.T) {
	out := renderWaits(t, nil)
	assert.NotContains(t, out, "<section")
	assert.NotContains(t, out, "Waiting on you")
	assert.NotContains(t, out, "help-waits")
}

func TestReviewWaits_RowsShowReasonAndEscapeText(t *testing.T) {
	out := renderWaits(t, []OwnerWait{
		one("HERO-1", "<img src=x onerror=alert(1)>", WaitPersonCheck, "tier contract", utc.Now()),
		one("HERO-2", "T", WaitMergeHeld, "[x](javascript:alert(1)) <script>alert(1)</script>", utc.Now().Add(-48*time.Hour)),
	})
	assert.Contains(t, out, "PERSON CHECK")
	assert.Contains(t, out, "MERGE HELD")
	assert.Contains(t, out, `href="/t/HERO-1"`)
	assert.Contains(t, out, `data-href="/t/HERO-1"`, "the whole row is a target")
	assert.Contains(t, out, ">2d<")
	assert.Contains(t, out, ">today<")
	assert.Contains(t, out, `data-dialog-open="help-waits"`)
	assert.NotContains(t, out, "<img src=x")
	assert.NotContains(t, out, "<script>alert")
}

type fakeTierViews struct {
	v map[bson.ObjectID]tasktier.TaskView
}

func (f fakeTierViews) TaskViews(_ context.Context, ts []*taskmodel.Task) ([]tasktier.TaskView, error) {
	out := make([]tasktier.TaskView, len(ts))
	for i, t := range ts {
		out[i] = f.v[t.ID]
	}
	return out, nil
}

type fakeDeliveries map[bson.ObjectID]*deliverymodel.Delivery

func (f fakeDeliveries) ByTasks(_ context.Context, ids []bson.ObjectID) (map[bson.ObjectID]*deliverymodel.Delivery, error) {
	out := map[bson.ObjectID]*deliverymodel.Delivery{}
	for _, id := range ids {
		if r, ok := f[id]; ok {
			out[id] = r
		}
	}
	return out, nil
}

func personCheckView(gates bool) tasktier.TaskView {
	return tasktier.TaskView{Gates: gates, Effective: tasktier.Effective{
		Applies: true, Known: true, Names: []string{"contract"}, Flags: tasktier.Flags{PersonCheck: true},
	}}
}

func waitsWorld(t *testing.T, tasks []*taskmodel.Task, views map[bson.ObjectID]tasktier.TaskView, recs fakeDeliveries) []OwnerWait {
	t.Helper()
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO", Name: "Hero"}
	for _, tk := range tasks {
		tk.ProjectID = p.ID
	}
	snap := &gtd.Snapshot{Index: gtd.NewIndex(tasks, []*projectmodel.Project{p}, utc.Now()), Projects: []*projectmodel.Project{p}}
	h := &Handler{log: zap.NewNop(), tierViews: fakeTierViews{views}, deliveries: recs}
	return h.tierWaits(context.Background(), snap)
}

// S1: a task in review whose tier asks for a person is listed with the reason.
func TestTierWaits_PersonCheckInReviewIsListed(t *testing.T) {
	review := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1", Title: "A", Status: taskmodel.StatusReview}
	other := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-2", Title: "B", Status: taskmodel.StatusReview}
	todo := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-3", Title: "C", Status: taskmodel.StatusTodo}
	rows := waitsWorld(t, []*taskmodel.Task{review, other, todo}, map[bson.ObjectID]tasktier.TaskView{
		review.ID: personCheckView(true),
		other.ID:  personCheckView(false), // gates off for its project: nothing waits
		todo.ID:   personCheckView(true),  // not in review: an agent can still be working on it
	}, nil)
	require.Len(t, rows, 1)
	assert.Equal(t, "HERO-1", rows[0].TaskKey)
	assert.Equal(t, WaitPersonCheck, rows[0].Items[0].Reason)
	assert.Contains(t, rows[0].Items[0].Detail, "contract")
}

func TestTierWaits_HeldMergeOfAnOpenPRIsListed(t *testing.T) {
	now := utc.Now()
	held := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-4", Title: "D", Status: taskmodel.StatusInProgress}
	rec := &deliverymodel.Delivery{
		PRs: []deliverymodel.PR{{Repo: "o/r", Number: 7, State: "open"}},
		AutoMerges: []deliverymodel.AutoMerge{
			{Repo: "o/r", Number: 7, SHA: "a", Outcome: deliverymodel.AutoMergeNotMerged, Reason: tasktier.HoldPrefix + ": tier contract does not allow auto-merge", At: now},
		},
	}
	rows := waitsWorld(t, []*taskmodel.Task{held}, map[bson.ObjectID]tasktier.TaskView{held.ID: {Gates: true, Effective: tasktier.Effective{Applies: true}}}, fakeDeliveries{held.ID: rec})
	require.Len(t, rows, 1)
	assert.Equal(t, WaitMergeHeld, rows[0].Items[0].Reason)
	assert.Equal(t, "Auto-merge is held: tier contract does not allow auto-merge. Merge the PR yourself, change the task's tier, or send it back.", rows[0].Items[0].Detail)
}

// On hold nobody can check the task yet, but its held merge still waits for a person.
func TestTierWaits_OnHoldOnlyTheMergeWaits(t *testing.T) {
	mk := func(key string) *taskmodel.Task {
		return &taskmodel.Task{ID: bson.NewObjectID(), Key: key, Title: "E", Status: taskmodel.StatusHold, HeldFrom: taskmodel.StatusReview}
	}
	check, merge := mk("DEMO-1"), mk("DEMO-2")
	rec := &deliverymodel.Delivery{
		PRs:        []deliverymodel.PR{{Repo: "o/r", Number: 7, State: "open"}},
		AutoMerges: []deliverymodel.AutoMerge{{Repo: "o/r", Number: 7, SHA: "a", Outcome: deliverymodel.AutoMergeNotMerged, Reason: tasktier.HoldPrefix + ": x", At: utc.Now()}},
	}
	rows := waitsWorld(t, []*taskmodel.Task{check, merge}, map[bson.ObjectID]tasktier.TaskView{check.ID: personCheckView(true), merge.ID: personCheckView(true)}, fakeDeliveries{merge.ID: rec})
	require.Len(t, rows, 1)
	assert.Equal(t, "DEMO-2", rows[0].TaskKey)
	require.Len(t, rows[0].Items, 1)
	assert.Equal(t, WaitMergeHeld, rows[0].Items[0].Reason)
}

func TestHeldEntry(t *testing.T) {
	now := utc.Now()
	hold := deliverymodel.AutoMerge{Repo: "o/r", Number: 7, SHA: "a", Outcome: deliverymodel.AutoMergeNotMerged, Reason: tasktier.HoldPrefix + ": x", At: now}
	open := []deliverymodel.PR{{Repo: "o/r", Number: 7, State: "open"}}
	tests := []struct {
		name string
		rec  deliverymodel.Delivery
		held bool
	}{
		{"hold on an open PR", deliverymodel.Delivery{PRs: open, AutoMerges: []deliverymodel.AutoMerge{hold}}, true},
		{"unlisted-files block counts", deliverymodel.Delivery{PRs: open, AutoMerges: []deliverymodel.AutoMerge{{Repo: "o/r", Number: 7, SHA: "a", Outcome: deliverymodel.AutoMergeNotMerged, Reason: "too many; " + tasktier.UnavailableMark, At: now}}}, true},
		{"PR merged since", deliverymodel.Delivery{PRs: []deliverymodel.PR{{Repo: "o/r", Number: 7, State: deliverymodel.PRMerged}}, AutoMerges: []deliverymodel.AutoMerge{hold}}, false},
		{"PR closed", deliverymodel.Delivery{PRs: []deliverymodel.PR{{Repo: "o/r", Number: 7, State: deliverymodel.PRClosed}}, AutoMerges: []deliverymodel.AutoMerge{hold}}, false},
		{"another reason", deliverymodel.Delivery{PRs: open, AutoMerges: []deliverymodel.AutoMerge{{Repo: "o/r", Number: 7, SHA: "a", Outcome: deliverymodel.AutoMergeNotMerged, Reason: "the PR is not mergeable", At: now}}}, false},
		{"newer entry of the same PR replaced the hold", deliverymodel.Delivery{PRs: open, AutoMerges: []deliverymodel.AutoMerge{hold, {Repo: "o/r", Number: 7, SHA: "b", Outcome: deliverymodel.AutoMergeCheckFailed, At: now.Add(time.Minute)}}}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.held, heldEntry(&tc.rec) != nil)
		})
	}
}

func TestClip(t *testing.T) {
	assert.Equal(t, "a b", clip("a\n  b"))
	assert.Len(t, []rune(clip(string(make([]rune, 500)))), maxWaitDetail)
}

// deskTasks is a task service that also is a question desk: only the open
// questions listing is real.
type deskTasks struct {
	task.Service
	task.QuestionDesk
	open []*taskmodel.Task
}

func (d deskTasks) ListOpenQuestions(context.Context) ([]*taskmodel.Task, error) { return d.open, nil }

func TestQuestionWaits_OneRowPerTaskWithTheOpenQuestion(t *testing.T) {
	asked := utc.Now()
	tk := &taskmodel.Task{Key: "HERO-9", Title: "Q", Questions: []taskmodel.Question{
		{ID: "Q1", Text: "answered already", Answer: "yes", AnsweredAt: &asked},
		{ID: "Q4", Text: "being sorted", Triage: &taskmodel.QuestionTriage{State: taskmodel.TriagePending}},
		{ID: "Q5", Text: "went back", Triage: &taskmodel.QuestionTriage{State: taskmodel.TriageReturned}},
		{ID: "Q2", Text: "Which   tier?\nPlease", AskedAt: asked},
		{ID: "Q3", Text: "second open one"},
	}}
	h := &Handler{log: zap.NewNop(), tasks: deskTasks{open: []*taskmodel.Task{tk}}}
	rows := h.questionWaits(context.Background())
	require.Len(t, rows, 1)
	assert.Equal(t, one("HERO-9", "Q", WaitQuestion, "Asks: Which tier? Please", asked), rows[0])
}

// A task that waits on two things is one row with both, the older time wins,
// and rows are oldest first.
func TestGroupWaits(t *testing.T) {
	now := utc.Now()
	rows := groupWaits([]OwnerWait{
		one("HERO-2", "B", WaitQuestion, "q", now),
		one("HERO-1", "A", WaitMergeHeld, "held", now.Add(-time.Hour)),
		one("HERO-2", "B", WaitPersonCheck, "check", now.Add(-48*time.Hour)),
	})
	require.Len(t, rows, 2)
	assert.Equal(t, "HERO-2", rows[0].TaskKey)
	assert.Len(t, rows[0].Items, 2)
	assert.Equal(t, now.Add(-48*time.Hour), rows[0].Since)
	assert.Equal(t, "HERO-1", rows[1].TaskKey)
}

// switchedViews counts the full resolves and answers the cheap switch read.
type switchedViews struct {
	fakeTierViews
	on       bool
	resolved *int
}

func (s switchedViews) TaskViews(ctx context.Context, ts []*taskmodel.Task) ([]tasktier.TaskView, error) {
	*s.resolved++
	return s.fakeTierViews.TaskViews(ctx, ts)
}

func (s switchedViews) GatesOnForProject(context.Context, bson.ObjectID) (bool, error) {
	return s.on, nil
}

// With no project's gates on, the Review page never resolves a tier: it pays
// the switch read only. With them on, the tasks are resolved as before.
func TestTierWaits_SwitchOffSkipsTheResolve(t *testing.T) {
	for _, on := range []bool{false, true} {
		review := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1", Title: "A", Status: taskmodel.StatusReview}
		p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO", Name: "Hero"}
		review.ProjectID = p.ID
		snap := &gtd.Snapshot{Index: gtd.NewIndex([]*taskmodel.Task{review}, []*projectmodel.Project{p}, utc.Now()), Projects: []*projectmodel.Project{p}}
		n := 0
		h := &Handler{log: zap.NewNop(), tierViews: switchedViews{
			fakeTierViews: fakeTierViews{map[bson.ObjectID]tasktier.TaskView{review.ID: personCheckView(true)}}, on: on, resolved: &n,
		}}
		rows := h.tierWaits(context.Background(), snap)
		if on {
			assert.Equal(t, 1, n)
			assert.Len(t, rows, 1)
		} else {
			assert.Equal(t, 0, n, "no tier resolved while the gates are off")
			assert.Empty(t, rows)
		}
	}
}
