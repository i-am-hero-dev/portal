package service

import (
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

const (
	backSHA = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	fixSHA  = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
)

// dispatchWorld is a task that was sent back at backSHA, with the planner, the look at
// pushed work, the place of the reviewer and the start of a hosted run as the waiter has
// them. Only what is stored, and GitHub, is in memory behind the mocks.
type dispatchWorld struct {
	t       *testing.T
	every   bool
	author  string // the model that did the work
	task    *taskmodel.Task
	said    []*taskmodel.Comment
	report  *taskmodel.Comment
	record  deliverymodel.Delivery
	stored  []*reaction.Record
	runs    []*model.Run
	checks  int // runs of the older pipeline, one that Claude reads with a prompt of its own
	budgets []bson.ObjectID
	plan    *dayPlan
	between func() // happens once, after a start has read the task and before it takes the place
	mocks   *dispatchMocks
}

func newDispatchWorld(t *testing.T, author string, every bool) *dispatchWorld {
	t.Helper()
	w := &dispatchWorld{t: t, author: author, every: every, plan: newDayPlan(t), task: &taskmodel.Task{
		ID: bson.NewObjectID(), TenantID: "alice", Key: "DEMO-1", Title: "prices", ProjectID: bson.NewObjectID(), Status: taskmodel.StatusInProgress,
	}}
	w.record = deliverymodel.Delivery{TaskID: w.task.ID, TaskKey: "DEMO-1", Commits: []deliverymodel.Commit{{Repo: "acme/shop", SHA: backSHA, Title: "feat: prices (DEMO-1)", OnDefault: true}}}
	holder, reviewer := "tok#1", "tok#codex-9"
	if author == reaction.CodexModel {
		holder, reviewer = "tok#codex-1", "tok#9"
	}
	at := utc.Now().Add(-time.Hour)
	w.said = []*taskmodel.Comment{
		{AuthorID: holder, CreatedAt: at.Add(-time.Hour), Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, HolderID: holder, Commits: []taskmodel.CommitRef{{SHA: backSHA}}}},
		{AuthorID: reviewer, CreatedAt: at, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: backSHA}},
	}
	w.report = w.said[0]
	w.mocks = newDispatchMocks(w)
	return w
}
