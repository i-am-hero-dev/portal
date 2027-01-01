//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// tried is a task with runs that an orchestrator started on it, one a minute.
type tried struct {
	*counted
	task bson.ObjectID
	at   time.Time
}

func newTried(t *testing.T) *tried {
	return &tried{counted: newCounted(t), task: bson.NewObjectID(), at: utc.Now().Add(-time.Hour)}
}

func (r *tried) ends(handedOver bool) {
	r.at = r.at.Add(time.Minute)
	id := bson.NewObjectID()
	r.record(id, r.task, "DEMO-2", r.at)
	r.agentRun(bson.M{"_id": id, "taskID": r.task, "state": runnermodel.RunCleaned, "handedOver": handedOver})
}

func (r *tried) noResult() int {
	r.t.Helper()
	n, err := r.facts.NoResult(r.ctx, r.project, r.task, 2)
	require.NoError(r.t, err)
	return n
}

func TestNoResult_AHandOverIsAResult(t *testing.T) {
	r := newTried(t)
	r.ends(false)
	assert.Equal(t, 1, r.noResult())
	r.ends(false)
	assert.Equal(t, 2, r.noResult())
	r.ends(true)
	assert.Equal(t, 0, r.noResult())
	r.ends(false)
	assert.Equal(t, 1, r.noResult())
	r.ends(false)
	assert.Equal(t, 2, r.noResult())
	r.ends(false)
	assert.Equal(t, 2, r.noResult(), "no more than the limit is counted")
	n, err := r.facts.NoResult(r.ctx, r.project, bson.NewObjectID(), 2)
	require.NoError(t, err)
	assert.Zero(t, n, "another task")
	_, err = r.ses.Collection("orchestrator_runs").UpdateMany(r.ctx, bson.M{"tenantID": r.tenant, "role": model.RoleExecutor}, bson.M{"$set": bson.M{"role": model.RoleReview}})
	require.NoError(t, err)
	assert.Zero(t, r.noResult(), "only runs that worked on it")
}

func TestNoResult_ANewTitleOpensTheTaskAgain(t *testing.T) {
	r := newTried(t)
	r.insertTask(bson.M{})
	r.ends(false)
	r.ends(false)
	require.Equal(t, 2, r.noResult())
	_, err := r.ses.Collection("tasks").UpdateOne(r.ctx, bson.M{"_id": r.task}, bson.M{"$set": bson.M{"editedAt": r.at.Add(time.Second)}})
	require.NoError(t, err)
	r.ends(false)
	assert.Equal(t, 1, r.noResult())
}

func (r *tried) insertTask(doc bson.M) {
	doc["_id"], doc["tenantID"] = r.task, r.tenant
	_, err := r.ses.Collection("tasks").InsertOne(r.ctx, doc)
	require.NoError(r.t, err)
}

func TestNoResult_AChangeOpensTheTaskAgain(t *testing.T) {
	type change func(r *tried, at time.Time)
	onTask := func(field string, value func(at time.Time) bson.M) change {
		return func(r *tried, at time.Time) { r.insertTask(bson.M{field: bson.A{value(at)}}) }
	}
	beside := func(collection string, doc func(at time.Time) bson.M) change {
		return func(r *tried, at time.Time) {
			d := doc(at)
			d["tenantID"], d["taskID"] = r.tenant, r.task
			_, err := r.ses.Collection(collection).InsertOne(r.ctx, d)
			require.NoError(r.t, err)
		}
	}
	comment := func(kind, name string) change {
		return beside("task_comments", func(at time.Time) bson.M {
			return bson.M{"createdAt": at, "authorType": kind, "authorName": name}
		})
	}
	status := func(kind, name string, auto bool) change {
		return onTask("statusHistory", func(at time.Time) bson.M {
			return bson.M{"to": "todo", "changedAt": at, "actorType": kind, "actorName": name, "auto": auto}
		})
	}
	tag := func(by string) change {
		return onTask("tagHistory", func(at time.Time) bson.M { return bson.M{"key": "home", "by": by, "at": at} })
	}
	for name, c := range map[string]struct {
		do    change
		opens bool
	}{
		"the owner answers":             {onTask("questions", func(at time.Time) bson.M { return bson.M{"id": "Q1", "answer": "yes", "answeredAt": at} }), true},
		"a new description":             {beside("task_description_history", func(at time.Time) bson.M { return bson.M{"changedAt": at, "authorType": "user"} }), true},
		"a comment of a person":         {comment("user", ""), true},
		"a comment of a session":        {comment("agent", "writer-agent"), true},
		"a person moves it":             {status("user", "", false), true},
		"a person tags it":              {tag("you"), true},
		"a report of a run":             {comment("agent", "Run DEMO-2 · key 4eac1f"), false},
		"a comment of the orchestrator": {comment("agent", "orchestrator of DEMO · key 4eac1f"), false},
		"a comment of iamhero":          {comment("system", ""), false},
		"iamhero gives the task back":   {status("system", "", true), false},
		"a run tags it":                 {tag("Run DEMO-2"), false},
		"iamhero closes a question": {onTask("questions", func(at time.Time) bson.M {
			return bson.M{"id": "Q1", "answer": "Task cancelled: duplicate", "answeredWith": "moot", "answeredAt": at}
		}), false},
		"the owner answered long before": {onTask("questions", func(at time.Time) bson.M {
			return bson.M{"id": "Q1", "answer": "yes", "answeredAt": at.Add(-time.Hour)}
		}), false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTried(t)
			r.ends(false)
			r.ends(false)
			c.do(r, r.at.Add(time.Second))
			if !c.opens {
				assert.Equal(t, 2, r.noResult())
				return
			}
			assert.Zero(t, r.noResult())
			r.ends(false)
			r.ends(false)
			assert.Equal(t, 2, r.noResult())
		})
	}
}
