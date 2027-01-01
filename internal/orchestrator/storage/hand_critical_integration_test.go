//go:build integration

package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

func (r *handRig) critical(status string, change func(*taskmodel.Task)) *taskmodel.Task {
	return r.put("DEMO-80", status, taskmodel.PriorityCritical, change)
}

func (r *handRig) criticalStep() *orchestrator.CriticalStep {
	r.t.Helper()
	step, err := r.events.CriticalOpen(r.ctx, r.project, r.now, func(context.Context, *taskmodel.Task) error { return nil })
	require.NoError(r.t, err)
	return step
}

func (r *handRig) criticalOpen() bool { r.t.Helper(); return r.criticalStep() != nil }

func named(step string) *orchestrator.CriticalStep {
	return &orchestrator.CriticalStep{TaskKey: "DEMO-80", Step: step}
}

func TestCriticalOpen_AReviewWithoutAReader(t *testing.T) {
	r := newHand(t)
	k := r.critical(taskmodel.StatusReview, nil)
	assert.Equal(t, named(orchestrator.CriticalUnread), r.criticalStep(), "no review yet")
	hold := func(until time.Time) {
		r.change(k, bson.M{"reviewHold": &taskmodel.ReviewHold{ID: bson.NewObjectID(), Reviewer: "rev", ExpiresAt: until}})
	}
	hold(r.now.Add(-time.Second))
	assert.True(t, r.criticalOpen(), "the review ran out")
	hold(r.now.Add(time.Hour))
	assert.False(t, r.criticalOpen())
}

func TestCriticalOpen_AReviewThatWaits(t *testing.T) {
	for name, wait := range map[string]func(r *handRig, k *taskmodel.Task){
		"a run reads it": func(r *handRig, k *taskmodel.Task) {
			r.insert("agent_runs", bson.M{"tenantID": r.tenant, "taskID": k.ID, "state": "running", "live": true})
		},
		"its production check starts with the deploy": func(r *handRig, k *taskmodel.Task) {
			r.says(k, taskmodel.ReviewOK, r.now.Add(-time.Minute))
			r.change(k, bson.M{"scenarios": []taskmodel.Scenario{{ID: "S1", Tag: "prod", Text: "@prod"}}})
			merged := bson.M{"repo": "acme/app", "number": 6, "state": "merged", "branch": "hero/DEMO", "base": "main",
				"headSHA": handSHA, "mergeSHA": handSHA, "at": r.now.Add(-time.Hour)}
			r.insert("task_deliveries", bson.M{"tenantID": r.tenant, "projectID": r.project, "taskID": k.ID, "taskKey": k.Key, "prs": bson.A{merged}})
		},
		"only a deploy is missing, for days": func(r *handRig, k *taskmodel.Task) {
			r.says(k, taskmodel.ReviewOK, r.now.Add(-49*time.Hour))
			merged := bson.M{"repo": "acme/app", "number": 6, "state": "merged", "branch": "hero/DEMO", "base": "",
				"headSHA": handSHA, "mergeSHA": handSHA, "at": r.now.Add(-48 * time.Hour)}
			r.insert("release_lines", bson.M{"tenantID": r.tenant, "projectID": r.project, "repo": "acme/app"}) // it deploys
			r.insert("task_deliveries", bson.M{"tenantID": r.tenant, "projectID": r.project, "taskID": k.ID, "taskKey": k.Key, "prs": bson.A{merged}})
		},
		"a question to the owner": func(r *handRig, k *taskmodel.Task) {
			r.change(k, bson.M{"questions": []taskmodel.Question{{ID: "Q1", AskedAt: r.now}}})
		},
		"an open dependency": func(r *handRig, k *taskmodel.Task) {
			dep := r.put("DEMO-70", taskmodel.StatusTodo, taskmodel.PriorityLow, func(t *taskmodel.Task) { t.Assignment = r.given("two", r.now.Add(time.Hour)) })
			r.change(k, bson.M{"dependsOn": []bson.ObjectID{dep.ID}})
		},
		"an open subtask": func(r *handRig, k *taskmodel.Task) {
			r.put("DEMO-70", taskmodel.StatusTodo, taskmodel.PriorityMedium, func(t *taskmodel.Task) { t.ParentTaskID, t.Assignment = &k.ID, r.given("two", r.now.Add(time.Hour)) })
		},
		"a reader of its text": func(r *handRig, k *taskmodel.Task) {
			r.change(k, bson.M{"reading": &taskmodel.Reading{ID: bson.NewObjectID(), SessionID: "reader", StartedAt: r.now, ExpiresAt: r.now.Add(time.Hour)}})
		},
		"the PRD review": func(r *handRig, k *taskmodel.Task) {
			r.change(k, bson.M{"prdReview": &taskmodel.PRDReview{State: taskmodel.PRDReviewPending, At: r.now}})
		},
		"a decision":       func(r *handRig, k *taskmodel.Task) { r.decision(k) },
		"a later date":     func(r *handRig, k *taskmodel.Task) { r.change(k, bson.M{"deferUntil": r.now.Add(24 * time.Hour)}) },
		"closed meanwhile": func(r *handRig, k *taskmodel.Task) { r.change(k, bson.M{"status": taskmodel.StatusDone}) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			wait(r, r.critical(taskmodel.StatusReview, nil))
			assert.False(t, r.criticalOpen())
		})
	}
}

// A missing deploy hides the closing only while nothing else is left for a session.
func TestCriticalOpen_ADeployAndSomethingElse(t *testing.T) {
	for name, left := range map[string]func(r *handRig) bson.M{
		"a manual scenario": func(*handRig) bson.M {
			return bson.M{"scenarios": []taskmodel.Scenario{{ID: "S1", Tag: "manual", Text: "@manual"}}}
		},
		"a window that ended": func(r *handRig) bson.M {
			until := r.now.Add(-time.Hour)
			return bson.M{"heldBy": &taskmodel.HeldReason{Kind: taskmodel.HeldWindow, Text: "a day of access log", Until: &until}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			k := r.critical(taskmodel.StatusReview, nil)
			r.says(k, taskmodel.ReviewOK, r.now.Add(-49*time.Hour))
			r.insert("release_lines", bson.M{"tenantID": r.tenant, "projectID": r.project, "repo": "acme/app"})
			merged := bson.M{"repo": "acme/app", "number": 6, "state": "merged", "base": "", "headSHA": handSHA, "mergeSHA": handSHA, "at": r.now.Add(-48 * time.Hour)}
			r.insert("task_deliveries", bson.M{"tenantID": r.tenant, "projectID": r.project, "taskID": k.ID, "taskKey": k.Key, "prs": bson.A{merged}})
			assert.False(t, r.criticalOpen())
			r.change(k, left(r))
			assert.True(t, r.criticalOpen())
		})
	}
}

// A review that waits for its tests is no step; once they are over, nobody has it.
func TestCriticalOpen_AReviewThatWaitsForTests(t *testing.T) {
	r := newHand(t)
	r.critical(taskmodel.StatusReview, nil)
	waits, failed := true, error(nil)
	r.events.WithTests(func(context.Context, *taskmodel.Task, []string) (bool, error) { return waits, failed })
	assert.False(t, r.criticalOpen())
	waits = false
	assert.True(t, r.criticalOpen())
	failed = errors.New("away")
	_, err := r.events.CriticalOpen(r.ctx, r.project, r.now, func(context.Context, *taskmodel.Task) error { return nil })
	assert.ErrorContains(t, err, "away")
}

// Its ok is there and nothing is left but the closing, or a production check that no deploy
// will start, or that failed: that step has nobody, unless somebody holds it.
func TestCriticalOpen_ToClose(t *testing.T) {
	prod := []taskmodel.Scenario{{ID: "S1", Tag: "prod", Text: "@prod"}}
	for name, left := range map[string]func(r *handRig) bson.M{
		"the closing":             func(*handRig) bson.M { return bson.M{"key": "DEMO-80"} },
		"a check without a merge": func(*handRig) bson.M { return bson.M{"scenarios": prod} },
		"a check that failed": func(r *handRig) bson.M {
			return bson.M{"scenarios": prod, "prodChecks": []taskmodel.ProdCheck{{ScenarioID: "S1", URL: "https://example.com/", At: r.now}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			k := r.critical(taskmodel.StatusReview, nil)
			r.says(k, taskmodel.ReviewOK, r.now.Add(-time.Minute))
			r.change(k, left(r))
			assert.Equal(t, named(orchestrator.CriticalUnclosed), r.criticalStep())
			r.change(k, bson.M{"claim": bson.M{"actorID": "bob", "sessionID": "two", "expiresAt": r.now.Add(time.Hour)}})
			assert.False(t, r.criticalOpen(), "the claim is on the step that is left")
		})
	}
}

// Its author handed it over and still has the claim, or an assignment is left: nobody reviews it.
func TestCriticalOpen_AReviewHeldByItsAuthor(t *testing.T) {
	for _, field := range []string{"claim", "assignment"} {
		t.Run(field, func(t *testing.T) {
			r := newHand(t)
			k := r.critical(taskmodel.StatusReview, nil)
			r.change(k, bson.M{field: bson.M{"id": bson.NewObjectID(), "actorID": "bob", "sessionID": "two", "assignedAt": r.now, "expiresAt": r.now.Add(time.Hour)}})
			assert.True(t, r.criticalOpen())
			r.change(k, bson.M{"reviewHold": &taskmodel.ReviewHold{ID: bson.NewObjectID(), Reviewer: "rev", ExpiresAt: r.now.Add(time.Hour)}})
			assert.False(t, r.criticalOpen(), "a review began")
		})
	}
}

func TestCriticalOpen_ToStart(t *testing.T) {
	for name, tc := range map[string]struct {
		wait func(r *handRig, k *taskmodel.Task)
		open bool
	}{
		"nobody has it": {func(*handRig, *taskmodel.Task) {}, true},
		"reader": {func(r *handRig, k *taskmodel.Task) {
			r.change(k, bson.M{"reading": &taskmodel.Reading{ID: bson.NewObjectID(), SessionID: "reader", StartedAt: r.now, ExpiresAt: r.now.Add(time.Hour)}})
		}, false},
		"decision": {func(r *handRig, k *taskmodel.Task) { r.decision(k) }, false},
		"open dependency": {func(r *handRig, k *taskmodel.Task) {
			dep := r.put("DEMO-70", taskmodel.StatusTodo, taskmodel.PriorityMedium, func(t *taskmodel.Task) { t.Assignment = r.given("two", r.now.Add(time.Hour)) })
			r.change(k, bson.M{"dependsOn": []bson.ObjectID{dep.ID}})
		}, false},
		"the PRD review": {func(r *handRig, k *taskmodel.Task) {
			r.change(k, bson.M{"prdReview": &taskmodel.PRDReview{State: taskmodel.PRDReviewPending, At: r.now}})
		}, false},
		"a back that waits for a measurement": {func(r *handRig, k *taskmodel.Task) {
			until, at := r.now.Add(24*time.Hour), r.now.Add(-time.Second)
			r.change(k, bson.M{"status": taskmodel.StatusInProgress, "statusHistory": []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedBy: "bob", ChangedAt: at}}})
			r.comment(k, &taskmodel.Comment{CreatedAt: at, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: handSHA,
				WaitsFor: &taskmodel.HeldReason{Kind: taskmodel.HeldWindow, Text: "a day of access log", Until: &until}}})
		}, false},
		"assigned": {func(r *handRig, k *taskmodel.Task) {
			r.change(k, bson.M{"assignment": r.given("two", r.now.Add(time.Hour))})
		}, false},
		"assigned until a moment ago": {func(r *handRig, k *taskmodel.Task) {
			r.change(k, bson.M{"assignment": r.given("two", r.now.Add(-time.Second))})
		}, true},
		"claimed": {func(r *handRig, k *taskmodel.Task) {
			r.change(k, bson.M{"claim": bson.M{"actorID": "bob", "expiresAt": r.now.Add(time.Hour)}})
		}, false},
		"claimed until a moment ago": {func(r *handRig, k *taskmodel.Task) {
			r.change(k, bson.M{"claim": bson.M{"actorID": "bob", "expiresAt": r.now.Add(-time.Second)}})
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			tc.wait(r, r.critical(taskmodel.StatusTodo, nil))
			assert.Equal(t, tc.open, r.criticalOpen())
		})
	}
}

// The refusal of a run names the task and tells a back from a task to start.
func TestCriticalOpen_NamesTheStep(t *testing.T) {
	r := newHand(t)
	k := r.critical(taskmodel.StatusTodo, nil)
	assert.Equal(t, named(orchestrator.CriticalToStart), r.criticalStep())
	at := r.now.Add(-time.Second)
	r.change(k, bson.M{"status": taskmodel.StatusInProgress, "statusHistory": []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedBy: "bob", ChangedAt: at}}})
	r.comment(k, &taskmodel.Comment{CreatedAt: at, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: handSHA}})
	assert.Equal(t, named(orchestrator.CriticalBack), r.criticalStep())
}

// A task that the hand-out may not start, such as one whose text nobody read, stops nothing;
// a failure to ask is an error.
func TestCriticalOpen_MayStartDecides(t *testing.T) {
	r := newHand(t)
	r.critical(taskmodel.StatusTodo, nil)
	ask := func(answer error) (*orchestrator.CriticalStep, error) {
		return r.events.CriticalOpen(r.ctx, r.project, r.now, func(context.Context, *taskmodel.Task) error { return answer })
	}
	open, err := ask(orchestrator.ErrTakenMeanwhile)
	require.NoError(t, err)
	assert.Nil(t, open)
	_, err = ask(errors.New("away"))
	assert.ErrorContains(t, err, "away")
}
