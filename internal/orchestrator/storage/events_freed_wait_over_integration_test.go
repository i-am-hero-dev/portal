//go:build integration

package storage_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// record changes the delivery record as delivery.Change does, at the time of the rig.
func (r *freedRig) record(k *taskmodel.Task, change func(d *deliverymodel.Delivery)) {
	r.t.Helper()
	d := deliverymodel.Delivery{ID: bson.NewObjectID(), TenantID: r.tenant, TaskID: k.ID, TaskKey: k.Key, ProjectID: r.project}
	recs := r.ses.Collection("task_deliveries")
	if err := recs.FindOne(r.ctx, bson.M{"taskID": k.ID}).Decode(&d); !errors.Is(err, mongo.ErrNoDocuments) {
		require.NoError(r.t, err)
	}
	d.Apply(r.at(), func(d *deliverymodel.Delivery) bool { change(d); return true })
	_, err := recs.ReplaceOne(r.ctx, bson.M{"_id": d.ID}, &d, options.Replace().SetUpsert(true))
	require.NoError(r.t, err)
}

// knows adds the commit, which is not live, to the delivery record of the task.
func (r *freedRig) knows(k *taskmodel.Task, sha string) {
	r.record(k, func(d *deliverymodel.Delivery) {
		d.AddCommit(&deliverymodel.Commit{Repo: "acme/shop", SHA: sha, OnDefault: true, At: r.at()})
	})
}

// deploys brings the commit to production as a deploy marker does.
func (r *freedRig) deploys(k *taskmodel.Task, sha string) {
	r.record(k, func(d *deliverymodel.Delivery) {
		d.SetDeploy(deliverymodel.Deploy{Env: deliverymodel.EnvProduction, SHA: sha, At: r.at()}, map[string]bool{sha: true})
	})
}

// sentToWait is DEMO-81, sent back to wait for w before the hub put it on hold.
func (r *freedRig) sentToWait(w *taskmodel.HeldReason) *taskmodel.Task {
	now := r.at().Add(-time.Second)
	k := r.put("DEMO-81", taskmodel.StatusInProgress, "", func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedBy: "bob", ChangedAt: now}}
	})
	r.comment(k, &taskmodel.Comment{CreatedAt: now, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: freedCommit, WaitsFor: w}})
	return k
}

// A back waits from its verdict on, so no run was told that it can be started before. The
// wait ends and the hub never got to put the task on hold: no hold log says when.
func TestWake_ABackWhoseWaitEndsBeforeTheHold(t *testing.T) {
	sha := strings.Repeat("c", 40)
	for name, tc := range map[string]struct {
		wait       func(r *freedRig) *taskmodel.HeldReason
		begin, end func(r *freedRig, k *taskmodel.Task)
	}{
		"the measurement ends": {
			wait: func(r *freedRig) *taskmodel.HeldReason {
				until := r.at().Add(10 * time.Minute)
				return &taskmodel.HeldReason{Kind: taskmodel.HeldWindow, Text: "ten minutes of access log", Until: &until}
			},
			begin: func(*freedRig, *taskmodel.Task) {},
			end:   func(*freedRig, *taskmodel.Task) {},
		},
		"the commit is deployed": {
			wait: func(*freedRig) *taskmodel.HeldReason {
				return &taskmodel.HeldReason{Kind: taskmodel.HeldDeploy, Ref: sha[:9]}
			},
			begin: func(r *freedRig, k *taskmodel.Task) { r.knows(k, sha) },
			end:   func(r *freedRig, k *taskmodel.Task) { r.deploys(k, sha) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFreed(t)
			k := r.sentToWait(tc.wait(r))
			tc.begin(r, k)
			assert.Zero(t, r.next("DEMO-82"), "it waits")
			r.skip += 10 * time.Minute
			tc.end(r, k)
			assert.Equal(t, 1, r.next("DEMO-83"))
			assert.Zero(t, r.next("DEMO-84"))
		})
	}
}
