//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	"iamhero.dev/pkg/utc"
)

// counted is a project with the records of its orchestrator's runs.
type counted struct {
	*money
	store *storage.Mongo
}

func newCounted(t *testing.T) *counted {
	m := newMoney(t)
	c := &counted{money: m, store: storage.New(m.ses)}
	require.NoError(t, c.store.EnsureIndexes(m.ctx))
	return c
}

func (c *counted) record(id, task bson.ObjectID, key string, at time.Time) {
	require.NoError(c.t, c.store.AddRun(c.ctx, &model.Run{ProjectID: c.project, RunID: id, Role: model.RoleExecutor, TaskKey: key, TaskID: task, At: at}))
}

// agentRun stores a run that ended today; doc changes it. No orchestrator record is
// made, as for a review that iamhero starts by itself.
func (c *counted) agentRun(doc bson.M) {
	now := utc.Now()
	all := bson.M{"_id": bson.NewObjectID(), "tenantID": c.tenant, "live": false, "state": "cleaned", "createdAt": now, "updatedAt": now, "sessionHigh": 3}
	for k, v := range doc {
		all[k] = v
	}
	_, err := c.ses.Collection("agent_runs").InsertOne(c.ctx, all)
	require.NoError(c.t, err)
}

// executor records a run on a task that is over and cost usd.
func (c *counted) executor(key string, task bson.ObjectID, usd float64, at time.Time) {
	id := bson.NewObjectID()
	c.record(id, task, key, at)
	c.agentRun(bson.M{"_id": id, "taskID": task, "createdAt": at, "hosted": priced(usd, utc.Now())})
}

// state reads what the orchestrator's state is made of: the cost of the day, the
// live executors and the live hosted reviews.
func (c *counted) state() (usd float64, unpriced, executors, reviewing int) {
	c.t.Helper()
	day := utc.Now().Truncate(24 * time.Hour)
	runs, err := c.store.Runs(c.ctx, c.project, day.Add(-30*24*time.Hour), day.Add(-24*time.Hour))
	require.NoError(c.t, err)
	reviews, err := c.facts.Reviews(c.ctx, c.project, day)
	require.NoError(c.t, err)
	got, err := c.facts.Day(c.ctx, c.project, runs, reviews, day, utc.Now())
	require.NoError(c.t, err)
	for _, r := range reviews {
		if r.CommitReview != nil && r.Live {
			reviewing++
		}
	}
	today := got.Work.Plus(got.Reviews)
	return today.USD, today.UnpricedRuns, len(got.Live), reviewing
}

func priced(usd float64, at time.Time) bson.M {
	return bson.M{"costUSD": usd, "costWhole": true, "costAt": at, "costHours": []bson.M{{"hour": at, "usd": usd}}}
}

// reviewStep is a review of a commit that cost 2 USD: the run has steps.
func reviewStep(at time.Time) []bson.M {
	return []bson.M{{"name": "review", "status": "ok", "startedAt": at, "endedAt": at, "costUSD": 2}}
}

func TestReviews_WhichCount(t *testing.T) {
	now := utc.Now()
	task := bson.NewObjectID()
	commit := bson.M{"kind": "check"}
	for name, tc := range map[string]struct {
		review   bson.M
		usd      float64
		unpriced int
	}{
		"of a commit":                        {bson.M{"taskID": task, "review": commit, "steps": reviewStep(now)}, 3, 0},
		"of its epic":                        {bson.M{"taskID": bson.NewObjectID(), "reviewTasks": []string{"DEMO-2", "DEMO-3"}, "hosted": priced(2, now)}, 3, 0},
		"live, with a cost so far":           {bson.M{"taskID": task, "review": commit, "live": true, "state": "running", "steps": reviewStep(now)}, 3, 0},
		"live since yesterday, no price yet": {bson.M{"taskID": bson.NewObjectID(), "reviewTasks": []string{"DEMO-3"}, "live": true, "state": "running", "createdAt": now.Add(-30 * time.Minute), "updatedAt": now.Add(-48 * time.Hour), "hosted": bson.M{}}, 1, 1},
		"without a known price":              {bson.M{"taskID": bson.NewObjectID(), "reviewTasks": []string{"DEMO-3"}, "hosted": bson.M{"costWhole": true}}, 1, 1},
		"of the first of two tries":          {bson.M{"taskID": task, "review": commit, "createdAt": now.Add(-90 * time.Minute), "steps": reviewStep(now)}, 3, 0},
		"before the run it started":          {bson.M{"taskID": task, "review": commit, "createdAt": now.Add(-3 * time.Hour), "steps": reviewStep(now)}, 1, 0},
		"of a task somebody else did":        {bson.M{"taskID": bson.NewObjectID(), "review": commit, "steps": reviewStep(now)}, 1, 0},
		"of an epic without its subtasks":    {bson.M{"taskID": task, "reviewTasks": []string{"DEMO-4"}, "hosted": priced(2, now)}, 1, 0},
		"a run of the owner on the task":     {bson.M{"taskID": task, "hosted": priced(2, now)}, 1, 0},
		"of another tenant":                  {bson.M{"tenantID": "bob", "taskID": task, "review": commit, "steps": reviewStep(now)}, 1, 0},
		"paid on another day":                {bson.M{"taskID": task, "review": commit, "steps": reviewStep(now.Add(-24 * time.Hour))}, 1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCounted(t)
			c.executor("DEMO-3", task, 0.5, now.Add(-2*time.Hour))
			c.executor("DEMO-3", task, 0.5, now.Add(-time.Hour))
			c.agentRun(tc.review)
			usd, unpriced, executors, _ := c.state()
			assert.InDelta(t, tc.usd, usd, 1e-9)
			assert.Equal(t, tc.unpriced, unpriced)
			assert.Zero(t, executors, "a review takes no place")
		})
	}
}

// The task was done long before its epic is reviewed.
func TestReviews_OldRunsStillCount(t *testing.T) {
	now := utc.Now()
	old := now.Add(-31 * 24 * time.Hour)
	ended := func(c *counted, at time.Time) {
		_, err := c.ses.Collection("orchestrator_runs").UpdateMany(c.ctx, bson.M{"tenantID": c.tenant}, bson.M{"$set": bson.M{"endedAt": at}})
		require.NoError(c.t, err)
	}
	// open records a second run of the task from long ago that cost 2 USD today.
	open := func(c *counted, live bool) {
		id, task := bson.NewObjectID(), bson.NewObjectID()
		c.record(id, task, "DEMO-1", old)
		c.agentRun(bson.M{"_id": id, "taskID": task, "live": live, "createdAt": old, "hosted": priced(2, now)})
	}
	for name, tc := range map[string]struct {
		today     func(c *counted, task bson.ObjectID)
		executors int
	}{
		"a review of its epic": {func(c *counted, _ bson.ObjectID) {
			ended(c, old)
			c.agentRun(bson.M{"taskID": bson.NewObjectID(), "reviewTasks": []string{"DEMO-3"}, "hosted": priced(2, now)})
		}, 0},
		"a review of its commit": {func(c *counted, task bson.ObjectID) {
			ended(c, old)
			c.agentRun(bson.M{"taskID": task, "review": bson.M{"kind": "check"}, "steps": reviewStep(now)})
		}, 0},
		"a price that came after the review": {func(c *counted, _ bson.ObjectID) {
			ended(c, old)
			c.agentRun(bson.M{"taskID": bson.NewObjectID(), "reviewTasks": []string{"DEMO-3"}, "updatedAt": now.Add(-48 * time.Hour), "createdAt": now.Add(-48 * time.Hour), "hosted": priced(2, now)})
		}, 0},
		"the run itself, still open": {func(c *counted, _ bson.ObjectID) { open(c, true) }, 1},
		"the run itself, over today": {func(c *counted, _ bson.ObjectID) {
			open(c, false)
			ended(c, now)
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCounted(t)
			id, task := bson.NewObjectID(), bson.NewObjectID()
			c.record(id, task, "DEMO-3", old)
			c.agentRun(bson.M{"_id": id, "taskID": task, "createdAt": old, "updatedAt": old, "hosted": priced(50, old)})
			tc.today(c, task)
			usd, _, executors, _ := c.state()
			assert.InDelta(t, 2, usd, 1e-9)
			assert.Equal(t, tc.executors, executors)
		})
	}
}

// A hosted review of a commit is of the project, whoever did the work and whoever
// started the review.
func TestReviews_HostedCommitReviews(t *testing.T) {
	now, c := utc.Now(), newCounted(t)
	commit := func(project bson.ObjectID, live bool) bson.M {
		return bson.M{"taskID": bson.NewObjectID(), "reviewTasks": []string{"DEMO-9"}, "reviewCommit": bson.M{"projectID": project, "sha": "1a2b3c4d"}, "live": live, "hosted": priced(2, now)}
	}
	c.agentRun(commit(c.project, true))
	c.agentRun(commit(c.project, false))
	c.agentRun(commit(bson.NewObjectID(), true))
	usd, _, executors, reviewing := c.state()
	assert.InDelta(t, 4, usd, 1e-9)
	assert.Equal(t, 1, reviewing)
	assert.Zero(t, executors)
}
