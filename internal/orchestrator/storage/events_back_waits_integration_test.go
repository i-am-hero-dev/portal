//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// waitingBack is a task in progress that a review sent back a moment ago to wait for w. The
// hub did not put it on hold yet.
func (r *handRig) waitingBack(w *taskmodel.HeldReason) *taskmodel.Task {
	now := r.now.Add(-time.Second)
	k := r.put("DEMO-81", taskmodel.StatusInProgress, taskmodel.PriorityMedium, func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedBy: "bob", ChangedAt: now}}
	})
	r.comment(k, &taskmodel.Comment{CreatedAt: now, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: fixCommit, WaitsFor: w}})
	return k
}

func (r *handRig) aDay() *taskmodel.HeldReason {
	until := r.now.Add(24 * time.Hour)
	return &taskmodel.HeldReason{Kind: taskmodel.HeldWindow, Text: "a day of access log", Until: &until}
}

func TestUnheldBacks_ABackThatWaits(t *testing.T) {
	r := newHand(t)
	k := r.waitingBack(r.aDay())
	assert.NotContains(t, r.unheld("one"), "DEMO-81", "nobody is looked for before the hub put it on hold")
	_, err := r.ses.Collection("task_comments").UpdateMany(r.ctx, bson.M{"taskID": k.ID}, bson.M{"$set": bson.M{"review.waitsFor.until": r.now.Add(-time.Second)}})
	require.NoError(t, err)
	assert.Contains(t, r.unheld("one"), "DEMO-81", "its time is over")

	sha := strings.Repeat("c", 40)
	deploy := &taskmodel.HeldReason{Kind: taskmodel.HeldDeploy, Ref: sha[:9]}
	for name, tc := range map[string]struct {
		known, live, lifted, waits bool
	}{
		"not live": {known: true, waits: true},
		"live":     {known: true, live: true},
		"unknown":  {},
		"lifted":   {known: true, lifted: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			k := r.waitingBack(deploy)
			if tc.known {
				rec := &deliverymodel.Delivery{ID: bson.NewObjectID(), TenantID: r.tenant, TaskID: k.ID, TaskKey: k.Key, ProjectID: r.project, Commits: []deliverymodel.Commit{{SHA: sha, OnDefault: true, At: r.now.Add(-time.Hour)}}}
				if tc.live {
					rec.Deploys = []deliverymodel.Deploy{{Env: deliverymodel.EnvProduction, SHA: sha, At: r.now}}
				}
				r.insert("task_deliveries", rec)
			}
			if tc.lifted {
				r.change(k, bson.M{"heldPassed": []string{deploy.ID()}})
			}
			_, listed := r.unheld("one")["DEMO-81"]
			assert.Equal(t, tc.waits, !listed)
		})
	}
}

// A back that waits was told to a run long ago. An assignment that runs out meanwhile, a
// silent session and a run that ends are no events, and nothing stands still.
func TestBetween_WhatHappensToTheHolderOfAWaitingBack(t *testing.T) {
	for name, onHold := range map[string]bool{"on hold": true, "before the hub put it on hold": false} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			k := r.waitingBack(r.aDay())
			begun := r.now
			if onHold {
				r.change(k, bson.M{"status": taskmodel.StatusHold, "heldFrom": taskmodel.StatusInProgress, "heldLog": bson.A{taskmodel.HeldChange{At: begun}}})
			}
			since := begun.Add(time.Minute)
			gone := since.Add(time.Second)
			r.change(k, bson.M{"assignment": taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "gone", AssignedAt: gone.Add(-time.Hour), ExpiresAt: gone}})
			r.insert("agent_stalls", bson.M{"tenantID": r.tenant, "taskKey": k.Key, "sessionID": "gone", "detectedAt": gone})
			r.insert("orchestrator_runs", bson.M{"tenantID": r.tenant, "projectID": r.project, "runID": bson.NewObjectID(), "taskKey": k.Key, "role": "executor", "endedAt": gone})
			between := func(from, until time.Time) []model.EventKind {
				t.Helper()
				events, err := r.events.Between(r.ctx, &orchestrator.EventQuery{ProjectID: r.project, ProjectKey: "DEMO", Since: from, Until: until})
				require.NoError(t, err)
				var kinds []model.EventKind
				for _, e := range events {
					if e.TaskKey == k.Key {
						kinds = append(kinds, e.Kind)
					}
				}
				return kinds
			}
			assert.Empty(t, between(since, since.Add(time.Hour)))
			stuck, err := r.events.Stuck(r.ctx, &orchestrator.StuckQuery{ProjectID: r.project, ProjectKey: "DEMO", At: since.Add(62 * time.Minute)})
			require.NoError(t, err)
			assert.Empty(t, stuck)

			if !onHold {
				return
			}
			over := since.Add(2 * time.Hour)
			r.change(k, bson.M{"status": taskmodel.StatusInProgress, "heldFrom": "", "heldPassed": []string{r.aDay().ID()}, "heldLog": bson.A{taskmodel.HeldChange{At: begun}, taskmodel.HeldChange{At: over, Ended: true}}})
			_, err = r.ses.Collection("task_comments").UpdateMany(r.ctx, bson.M{"taskID": k.ID}, bson.M{"$set": bson.M{"review.waitsFor.until": over}})
			require.NoError(t, err)
			assert.Contains(t, between(over.Add(-time.Minute), over.Add(time.Minute)), model.EventUntaken, "the hold is over")
		})
	}
}
