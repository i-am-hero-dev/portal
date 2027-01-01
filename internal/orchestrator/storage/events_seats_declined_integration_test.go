//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/orchestrator"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// seatsHanded is the task DEMO-2, which the session "one" saw 30 minutes ago; its turn
// ended paused ago.
func (r *handRig) seatsHanded(paused time.Duration, change func(*taskmodel.Task)) *taskmodel.Task {
	r.t.Helper()
	at := r.now.Truncate(time.Millisecond)
	seen := at.Add(-30 * time.Minute)
	r.open("one", bson.M{"endedAt": at.Add(-paused), "channelSeenAt": at.Add(5 * time.Hour), "mcpCallers": bson.A{"key#one"}})
	return r.put("DEMO-2", taskmodel.StatusTodo, "", func(k *taskmodel.Task) {
		k.CreatedAt = at.Add(-48 * time.Hour)
		k.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "one", SeenAt: &seen, AssignedAt: seen, ExpiresAt: at.Add(5 * time.Hour)}
		if change != nil {
			change(k)
		}
	})
}

func (r *handRig) seatsSession(set bson.M) {
	r.t.Helper()
	_, err := r.ses.Collection("agent_sessions").UpdateOne(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": "one"}, bson.M{"$set": set})
	require.NoError(r.t, err)
}

func (r *handRig) seatsDeclined() ([]orchestrator.Declined, time.Time) {
	r.t.Helper()
	out, next, err := r.events.Declined(r.ctx, r.project, 10*time.Minute, r.now)
	require.NoError(r.t, err)
	return out, next
}

// A seen assignment with no claim is declined after 10 minutes, with the last comment of
// the session on the task.
func TestWake_ASeenAssignmentWithoutAClaimIsDeclined(t *testing.T) {
	r := newHand(t)
	k := r.seatsHanded(11*time.Minute, nil)
	says := func(session string, ago time.Duration) *taskmodel.Comment {
		return r.comment(k, &taskmodel.Comment{AuthorID: "key#" + session, Body: "Not claimed.", CreatedAt: r.now.Add(-ago)})
	}
	says("one", 20*time.Minute)
	last := says("one", 12*time.Minute)
	says("two", 5*time.Minute)

	got, _ := r.seatsDeclined()
	require.Len(t, got, 1)
	assert.Equal(t, "DEMO-2", got[0].TaskKey)
	assert.Equal(t, "one", got[0].SessionID)
	assert.Equal(t, k.Assignment.ID, got[0].Decline.Assignment)
	require.NotNil(t, got[0].Decline.Comment)
	assert.Equal(t, last.ID, *got[0].Decline.Comment)
}

func TestWake_WhatIsNotDeclined(t *testing.T) {
	ago := func(r *handRig, d time.Duration) *time.Time {
		at := r.now.Add(-d).Truncate(time.Millisecond)
		return &at
	}
	for name, c := range map[string]struct {
		change  func(*handRig, *taskmodel.Task)
		session func(*handRig) bson.M
		after   func(*handRig, *taskmodel.Task)
	}{
		"not delivered":        {change: func(_ *handRig, k *taskmodel.Task) { k.Assignment.SeenAt = nil }},
		"seen a moment ago":    {change: func(r *handRig, k *taskmodel.Task) { k.Assignment.SeenAt = ago(r, 9*time.Minute) }},
		"in a turn that works": {session: func(*handRig) bson.M { return bson.M{"endedAt": nil} }},
		"paused for 9 minutes": {session: func(r *handRig) bson.M { return bson.M{"endedAt": ago(r, 9*time.Minute)} }},
		"claimed": {change: func(r *handRig, k *taskmodel.Task) {
			k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: r.now.Add(time.Hour)}
		}},
		"in review":    {change: func(_ *handRig, k *taskmodel.Task) { k.Status = taskmodel.StatusReview }},
		"on hold":      {change: func(_ *handRig, k *taskmodel.Task) { k.Status = taskmodel.StatusHold }},
		"off the hold": {change: func(r *handRig, k *taskmodel.Task) { k.LastStatusChangeAt = ago(r, time.Minute) }},
		"asks the owner": {change: func(r *handRig, k *taskmodel.Task) {
			k.Questions = []taskmodel.Question{{ID: "Q1", AskedAt: *ago(r, 20*time.Minute)}}
		}},
		"answered a moment ago": {change: func(r *handRig, k *taskmodel.Task) {
			k.Questions = []taskmodel.Question{{ID: "Q1", AskedAt: *ago(r, 20*time.Minute), AnsweredAt: ago(r, time.Minute)}}
		}},
		"works on another task": {after: func(r *handRig, _ *taskmodel.Task) {
			other := r.put("DEMO-3", taskmodel.StatusInProgress, "", func(k *taskmodel.Task) {
				k.Claim = &taskmodel.Claim{ActorID: "key#one", ExpiresAt: r.now.Add(5 * time.Hour)}
			})
			r.seatsSession(bson.M{"taskID": other.ID})
		}},
		"reviews another task": {after: func(r *handRig, _ *taskmodel.Task) {
			r.put("DEMO-3", taskmodel.StatusReview, "", func(k *taskmodel.Task) {
				k.ReviewHold = &taskmodel.ReviewHold{ID: bson.NewObjectID(), SessionID: "one", StartedAt: r.now, ExpiresAt: r.now.Add(time.Hour)}
			})
		}},
		"a run is on it": {after: func(r *handRig, k *taskmodel.Task) {
			r.insert("agent_runs", bson.M{"_id": bson.NewObjectID(), "tenantID": r.tenant, "taskID": k.ID, "state": runnermodel.RunRunning})
		}},
		"blocked": {change: func(r *handRig, k *taskmodel.Task) {
			k.DependsOn = []bson.ObjectID{r.todo("DEMO-3", taskmodel.StatusInProgress).ID}
		}},
		"one of two blockers is open": {change: func(r *handRig, k *taskmodel.Task) {
			k.BlockedBy = []bson.ObjectID{r.todo("DEMO-3", taskmodel.StatusDone).ID, r.todo("DEMO-5", taskmodel.StatusTodo).ID}
		}},
		"unblocked a moment ago": {change: func(r *handRig, k *taskmodel.Task) {
			k.DependsOn = []bson.ObjectID{r.put("DEMO-3", taskmodel.StatusDone, "", func(o *taskmodel.Task) {
				o.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusDone, ChangedAt: *ago(r, time.Minute)}}
			}).ID}
		}},
		"deferred":                   {change: func(r *handRig, k *taskmodel.Task) { k.DeferUntil = ago(r, -time.Hour) }},
		"its date came a moment ago": {change: func(r *handRig, k *taskmodel.Task) { k.DeferUntil = ago(r, time.Minute) }},
		"handed over":                {after: func(r *handRig, k *taskmodel.Task) { r.written(k, "one", handSHA, r.now.Add(-25*time.Minute)) }},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			r.seatsHanded(30*time.Minute, func(k *taskmodel.Task) {
				if c.change != nil {
					c.change(r, k)
				}
				if c.after != nil {
					c.after(r, k)
				}
			})
			if c.session != nil {
				r.seatsSession(c.session(r))
			}
			got, _ := r.seatsDeclined()
			assert.Empty(t, got)
		})
	}
}

// An idle Codex session reports the end of its turn every minute.
func TestWake_ASessionThatRepeatsItsEndIsDeclined(t *testing.T) {
	r := newHand(t)
	k := r.seatsHanded(0, nil)
	sessions := eventstore.NewMongoStorage(r.ses)
	apply := func(ago time.Duration, reopen bool) {
		at := r.now.Add(-ago)
		u := &eventmodel.SessionUpdate{SessionID: "one", At: at, Reopen: reopen}
		if !reopen {
			u.EndedAt = &at
		}
		require.NoError(t, sessions.ApplySession(r.ctx, u))
	}
	apply(26*time.Minute, true)
	for ago := 25 * time.Minute; ago > 0; ago -= 5 * time.Minute {
		apply(ago, false)
	}
	got, _ := r.seatsDeclined()
	require.Len(t, got, 1)

	r.change(k, bson.M{"assignment": nil})
	r.put("DEMO-4", taskmodel.StatusTodo, "", func(o *taskmodel.Task) { o.Assignment = k.Assignment })
	apply(2*time.Minute, true)
	apply(time.Minute, false)
	got, _ = r.seatsDeclined()
	assert.Empty(t, got, "a turn in between starts the time anew")
}

// The end of the 10 minutes is no event, so the read says when it is.
func TestWake_LooksAgainWhenThePauseIsLongEnough(t *testing.T) {
	r := newHand(t)
	r.seatsHanded(7*time.Minute, nil)
	got, next := r.seatsDeclined()
	assert.Empty(t, got)
	assert.WithinDuration(t, r.now.Add(3*time.Minute), next, time.Second)
}
