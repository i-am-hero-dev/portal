//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// stuckReviewed stores a task in review since three hours ago, with an ok a minute
// later and without a commit.
func (r *handRig) stuckReviewed(key string, change func(*taskmodel.Task)) *taskmodel.Task {
	at := r.now.Add(-3 * time.Hour)
	k := r.stuckPut(key, taskmodel.StatusReview, func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedAt: at}}
		if change != nil {
			change(k)
		}
	})
	r.says(k, taskmodel.ReviewOK, at.Add(time.Minute))
	return k
}

// Only a task with its ok that waits for nothing and that nobody has can be closed: its
// event says nothing is missing.
func TestStuck_WhatCanBeClosed(t *testing.T) {
	r := newHand(t)
	back := r.now.Add(-3*time.Hour + 2*time.Minute)
	restored := func(k *taskmodel.Task) {
		k.StatusHistory = append(
			k.StatusHistory,
			taskmodel.StatusChange{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedAt: back.Add(-90 * time.Second)},
			taskmodel.StatusChange{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedAt: back, Auto: true},
		)
	}
	// The ok replaced a back, so iamhero put the task in review again after it.
	closable := r.stuckReviewed("DEMO-20", restored)
	r.stuckReviewed("DEMO-21", func(k *taskmodel.Task) {
		k.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "manual", Text: "It answers"}}
	})
	r.stuckReviewed("DEMO-22", func(k *taskmodel.Task) {
		k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: r.now.Add(5 * time.Hour)}
	})
	got := r.stuckAt(r.now, "DEMO-1")
	assert.Equal(t, model.EventUnclosed, got["DEMO-20"].Kind)
	assert.Empty(t, got["DEMO-20"].Detail)
	assert.Equal(t, "Missing is a passing answer to manual scenario S1", got["DEMO-21"].Detail)
	assert.NotContains(t, got, "DEMO-22")

	events := r.between(back.Add(-time.Second), r.now)
	assert.NotContains(t, events, string(model.EventReview)+" DEMO-20", "iamhero's own move is no hand-over")
	r.change(closable, bson.M{"status": taskmodel.StatusDone})
	assert.NotContains(t, r.stuckAt(r.now, "DEMO-1"), "DEMO-20")
}

// The hold of a task ended with its measuring window: what is missing says so, and since
// when it stands still is the end of the window.
func TestStuck_AMeasuringWindowEnded(t *testing.T) {
	r := newHand(t)
	ended := r.now.Add(90 * time.Minute).UTC().Truncate(time.Millisecond)
	window := &taskmodel.HeldReason{Kind: taskmodel.HeldWindow, Text: "a day of latency", Until: &ended}
	manual := []taskmodel.Scenario{{ID: "S1", Tag: "test"}, {ID: "S3", Tag: "manual", Text: "A day of traffic"}}
	open := func(k *taskmodel.Task) {
		k.Scenarios, k.HeldBy = manual, window
		k.LastAnswers = []taskmodel.ScenarioResult{{ID: "S1", Result: "pass"}, {ID: "S3", Result: "not_run"}}
	}
	prod := func(k *taskmodel.Task) {
		k.HeldBy, k.Scenarios = window, []taskmodel.Scenario{{ID: "S1", Tag: "prod", Text: "It answers"}}
	}
	r.stuckReviewed("DEMO-20", open)
	r.stuckReviewed("DEMO-21", prod)
	measured := r.stuckReviewed("DEMO-22", func(k *taskmodel.Task) {
		open(k)
		k.LastAnswers[1].Result = "pass"
	})
	r.stuckReviewed("DEMO-23", func(k *taskmodel.Task) { open(k); k.Status, k.HeldFrom = taskmodel.StatusHold, taskmodel.StatusReview })
	failed := r.stuckReviewed("DEMO-24", prod)

	got := r.stuckAt(r.now.Add(62*time.Minute), "DEMO-1") // 28 minutes before the end
	assert.Equal(t, "Missing is a passing answer to manual scenario S3", got["DEMO-20"].Detail)
	assert.Equal(t, model.EventUnclosed, got["DEMO-22"].Kind)
	assert.Empty(t, got["DEMO-22"].Detail)
	assert.NotContains(t, got, "DEMO-21", "it waits for its production check")

	r.says(measured, taskmodel.ReviewOK, ended.Add(time.Minute))
	r.says(failed, taskmodel.ReviewOK, ended.Add(time.Minute))
	got = r.stuckAt(r.now.Add(124*time.Minute), "DEMO-1")
	missing := "Missing is a measurement: its window on production ended at " + ended.Format("2006-01-02 15:04 UTC") + " and no verdict came since"
	assert.Equal(t, missing+", and a passing answer to manual scenario S3", got["DEMO-20"].Detail)
	assert.Equal(t, missing+", and a production check that passes", got["DEMO-21"].Detail)
	assert.WithinDuration(t, ended, got["DEMO-20"].At, time.Millisecond)
	assert.Equal(t, "Missing is a production check that passes", got["DEMO-24"].Detail, "measured, and it failed")
	assert.Empty(t, got["DEMO-22"].Detail)
	assert.True(t, got["DEMO-22"].At.Before(r.now), "it was measured: nothing new")
	assert.NotContains(t, got, "DEMO-23", "it is on hold")
}

// The commit that a task reports can be in the delivery record of another task, as one
// merge that carries both. It has its ok and waits for nothing: it is named to be closed.
func TestStuck_AnOkWhoseCommitIsOnRecordOfAnotherTask(t *testing.T) {
	r := newHand(t)
	at := r.now.Add(-3 * time.Hour)
	mine := r.stuckReviewed("DEMO-20", nil)
	r.reports(mine, handSHA, at)
	other := r.put("DEMO-30", taskmodel.StatusDone, "", nil)
	r.pullsStore(other, "", nil) // its record holds the commit, merged to the default branch
	got := r.stuckAt(r.now.Add(62*time.Minute), "DEMO-1")
	assert.Equal(t, model.EventUnclosed, got["DEMO-20"].Kind)
	assert.Empty(t, got["DEMO-20"].Detail)
}
