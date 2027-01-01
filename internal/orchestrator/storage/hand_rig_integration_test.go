//go:build integration

package storage_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/storage"
	"iamhero.dev/internal/project"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// handSHA is the commit that the verdicts and reports of these tests are about.
var handSHA = strings.Repeat("b", 40)

// handRig is a project with what the reads of the hand-out look at.
type handRig struct {
	t       *testing.T
	ses     *mg.Session
	ctx     context.Context
	project bson.ObjectID
	tenant  string
	events  *storage.Events
	now     time.Time
}

func handSchema(ses *mg.Session) error { return storage.New(ses).EnsureIndexes(context.Background()) }

func newHand(t *testing.T) *handRig {
	r := &handRig{t: t, ses: dockermongo.PackageDatabase(t), tenant: "tenant-" + bson.NewObjectID().Hex(), project: bson.NewObjectID(), now: utc.Now()}
	require.NoError(t, handSchema(r.ses))
	r.ctx = project.WithOwnerSession(actor.Set(tenant.Set(context.Background(), r.tenant), actor.Actor{ID: "alice", Type: actor.TypeUser}))
	r.events = storage.NewEvents(r.ses)
	r.insert("projects", bson.M{"_id": r.project, "tenantID": r.tenant, "name": "Demo", "key": "DEMO", "status": "active"})
	return r
}

func (r *handRig) insert(coll string, doc any) {
	r.t.Helper()
	_, err := r.ses.Collection(coll).InsertOne(r.ctx, doc)
	require.NoError(r.t, err)
}

func (r *handRig) put(key, status, priority string, change func(*taskmodel.Task)) *taskmodel.Task {
	r.t.Helper()
	at := r.now.Add(-time.Hour)
	k := &taskmodel.Task{ID: bson.NewObjectID(), TenantID: r.tenant, ProjectID: r.project, Key: key, Title: "Do " + key, Status: status, Priority: priority,
		CreatedAt: at, UpdatedAt: at, Tags: []taskmodel.TagPair{{Key: "agent"}}}
	if change != nil {
		change(k)
	}
	r.insert("tasks", k)
	return k
}

func (r *handRig) change(k *taskmodel.Task, set bson.M) {
	r.t.Helper()
	_, err := r.ses.Collection("tasks").UpdateOne(r.ctx, bson.M{"_id": k.ID}, bson.M{"$set": set})
	require.NoError(r.t, err)
}

func (r *handRig) comment(k *taskmodel.Task, c *taskmodel.Comment) *taskmodel.Comment {
	c.TenantID, c.TaskID = r.tenant, k.ID
	if c.ID.IsZero() {
		c.ID = bson.NewObjectIDFromTimestamp(c.CreatedAt)
	}
	r.insert("task_comments", c)
	return c
}

func (r *handRig) says(k *taskmodel.Task, verdict string, at time.Time) *taskmodel.Comment {
	return r.comment(k, &taskmodel.Comment{CreatedAt: at, Review: &taskmodel.Review{Verdict: verdict, SHA: handSHA}})
}

func (r *handRig) reports(k *taskmodel.Task, sha string, at time.Time) {
	r.comment(k, &taskmodel.Comment{CreatedAt: at, Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, Commits: []taskmodel.CommitRef{{SHA: sha}}}})
}

func (r *handRig) decision(k *taskmodel.Task) {
	r.comment(k, &taskmodel.Comment{CreatedAt: r.now, Type: taskmodel.CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: "tok", AuthorName: "Claude Opus", Body: "Option A or B? I recommend A."})
}

// back is a task in progress that a review sent back a minute ago; author "" = unknown.
func (r *handRig) back(key, author string) (*taskmodel.Task, *taskmodel.Comment) {
	k := r.put(key, taskmodel.StatusInProgress, taskmodel.PriorityMedium, nil)
	if author != "" {
		from := r.now.Add(-2 * time.Hour)
		r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": author, "taskID": k.ID, "from": from, "to": from.Add(10 * time.Minute)})
		r.reports(k, handSHA[:9], from.Add(9*time.Minute))
	}
	return k, r.says(k, taskmodel.ReviewBack, r.now.Add(-time.Minute))
}

// open is a session with a live channel that rests.
func (r *handRig) open(id string, more bson.M) {
	row := bson.M{"tenantID": r.tenant, "sessionID": id, "endedAt": r.now.Add(-time.Hour), "lastEventAt": r.now, "channelSeenAt": r.now.Add(time.Minute)}
	for k, v := range more {
		row[k] = v
	}
	r.insert("agent_sessions", row)
}

func (r *handRig) given(session string, until time.Time) *taskmodel.Assignment {
	return &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: session, MessageID: bson.NewObjectID().Hex(), AssignedAt: r.now.Add(-time.Minute), ExpiresAt: until}
}

func (r *handRig) unheld(sessions ...string) map[string]orchestrator.UnheldBack {
	r.t.Helper()
	rows, err := r.events.UnheldBacks(r.ctx, &orchestrator.StuckQuery{ProjectID: r.project, ProjectKey: "DEMO", At: r.now}, sessions)
	require.NoError(r.t, err)
	out := map[string]orchestrator.UnheldBack{}
	for _, u := range rows {
		out[u.Task.Key] = u
	}
	return out
}
