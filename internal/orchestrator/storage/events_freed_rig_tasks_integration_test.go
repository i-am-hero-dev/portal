//go:build integration

package storage_test

import (
	"strings"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// freedCommit is the commit that the back of these tests is about.
var freedCommit = strings.Repeat("b", 40)

func (r *freedRig) task(k *taskmodel.Task) *taskmodel.Task {
	r.t.Helper()
	var out taskmodel.Task
	require.NoError(r.t, r.ses.Collection("tasks").FindOne(r.ctx, bson.M{"_id": k.ID}).Decode(&out))
	return &out
}

func (r *freedRig) moves(k *taskmodel.Task, from, to string) {
	change := taskmodel.StatusChange{From: from, To: to, ChangedBy: "bob", ChangedAt: r.at()}
	r.change(k, bson.M{"status": to, "statusHistory": append(r.task(k).StatusHistory, change)})
}

func (r *freedRig) closes(k *taskmodel.Task) {
	r.moves(k, taskmodel.StatusInProgress, taskmodel.StatusDone)
}

// written stores that the session held the task and reported the commit in that time.
func (r *freedRig) written(k *taskmodel.Task, session string, from time.Time) {
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": session, "taskID": k.ID, "from": from, "to": from.Add(10 * time.Minute)})
	r.reports(k, freedCommit[:9], from.Add(9*time.Minute))
}

// back is a task in progress that a review sent back; author "" = nobody knows who wrote it.
func (r *freedRig) back(key, author string) *taskmodel.Task {
	now := r.at()
	k := r.put(key, taskmodel.StatusInProgress, "", nil)
	if author != "" {
		r.written(k, author, now.Add(-2*time.Hour))
	}
	r.says(k, taskmodel.ReviewBack, now.Add(-time.Minute))
	return k
}

func (r *freedRig) open(id string, more bson.M) {
	row := bson.M{"tenantID": r.tenant, "sessionID": id, "endedAt": r.at().Add(-time.Hour), "lastEventAt": r.at(), "channelSeenAt": r.at().Add(time.Minute)}
	for k, v := range more {
		row[k] = v
	}
	r.insert("agent_sessions", row)
}

func (r *freedRig) session(id string, set bson.M) {
	r.t.Helper()
	_, err := r.ses.Collection("agent_sessions").UpdateOne(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": id}, bson.M{"$set": set})
	require.NoError(r.t, err)
}

// give assigns the task, as a hand-out does.
func (r *freedRig) give(k *taskmodel.Task, session string) {
	r.change(k, bson.M{"assignment": taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: session, AssignedAt: r.at().Add(-10 * time.Second), ExpiresAt: r.at().Add(time.Hour)}})
}

func (r *freedRig) drop(k *taskmodel.Task) {
	r.t.Helper()
	_, err := r.ses.Collection("tasks").UpdateOne(r.ctx, bson.M{"_id": k.ID}, bson.M{"$unset": bson.M{"assignment": "", "claim": ""}})
	require.NoError(r.t, err)
}

// refuses gives the task away in the name of the session, at the time of the test.
func (r *freedRig) refuses(k *taskmodel.Task, session string) {
	r.t.Helper()
	r.drop(k)
	r.change(k, bson.M{"refusals": append(r.task(k).Refusals, taskmodel.Refusal{SessionID: session, At: r.at(), AssignedAt: r.at().Add(-10 * time.Second)})})
}
