//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// ago is a time before the rig's now, as MongoDB keeps it.
func (r *handRig) ago(d time.Duration) time.Time { return r.now.Truncate(time.Millisecond).Add(-d) }

// sent is a task assigned to the session "one"; its message was delivered ago, never when
// that is 0, and nobody saw it.
func (r *handRig) sent(key string, delivered time.Duration, change func(*taskmodel.Task)) *taskmodel.Task {
	r.t.Helper()
	msg := bson.NewObjectID()
	row := bson.M{"_id": msg, "tenantID": r.tenant}
	if delivered > 0 {
		row["deliveredAt"] = r.ago(delivered)
	}
	r.insert("agent_messages", row)
	return r.put(key, taskmodel.StatusTodo, "", func(k *taskmodel.Task) {
		k.CreatedAt = r.ago(48 * time.Hour)
		k.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "one", MessageID: msg.Hex(),
			AssignedAt: r.ago(2 * time.Hour), ExpiresAt: r.ago(-5 * time.Hour)}
		if change != nil {
			change(k)
		}
	})
}

// hung is the session "one" in a turn whose last event was quiet ago.
func (r *handRig) hung(quiet time.Duration) {
	r.open("one", bson.M{"endedAt": nil, "lastEventAt": r.ago(quiet), "lastHook": "PostToolUse"})
}

func TestSilent_WhenADeliveredAssignmentEnds(t *testing.T) {
	const due = orchestrator.SilentAfter
	for name, c := range map[string]struct {
		delivered, quiet time.Duration
		// left is when to look again, zero for an assignment that ends now.
		left time.Duration
	}{
		"silent for the whole wait":            {delivered: due, quiet: time.Hour},
		"a second before":                      {delivered: due - time.Second, quiet: time.Hour, left: time.Second},
		"a tool call during the wait":          {delivered: time.Hour, quiet: due - time.Minute, left: time.Minute},
		"an event before the delivery":         {delivered: due - time.Minute, quiet: 2 * time.Hour, left: time.Minute},
		"not delivered yet: it is looked anew": {quiet: time.Hour, left: due},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			r.hung(c.quiet)
			r.sent("DEMO-2", c.delivered, nil)
			got, next := r.seatsDeclined()
			if c.left > 0 {
				assert.Empty(t, got)
				assert.WithinDuration(t, r.now.Add(c.left), next, 10*time.Millisecond)
				return
			}
			require.Len(t, got, 1)
			assert.True(t, got[0].Decline.Silent)
		})
	}
}

// An idle Codex session reports the same end again and again: the first one counts.
func TestSilent_ARepeatedEndOfTheTurnIsNoActivity(t *testing.T) {
	r := newHand(t)
	r.open("one", bson.M{"endedAt": r.ago(time.Second), "restsSince": r.ago(time.Hour), "lastEventAt": r.ago(time.Second)})
	r.sent("DEMO-2", orchestrator.SilentAfter, nil)
	got, _ := r.seatsDeclined()
	require.Len(t, got, 1)
	assert.True(t, got[0].Decline.Silent)
}

// Work on another task protects no silent assignment, and both of one session end at once.
func TestSilent_SeenInAHungTurnAndTwoAtOnce(t *testing.T) {
	r := newHand(t)
	r.hung(orchestrator.SilentAfter)
	other := r.put("DEMO-3", taskmodel.StatusInProgress, "", func(k *taskmodel.Task) {
		k.Claim = &taskmodel.Claim{ActorID: "key#one", ExpiresAt: r.ago(-time.Hour)}
	})
	_, err := r.ses.Collection("agent_sessions").UpdateOne(r.ctx, bson.M{"sessionID": "one"},
		bson.M{"$set": bson.M{"taskID": other.ID, "mcpCallers": bson.A{"key#one"}}})
	require.NoError(t, err)
	seen := r.ago(20 * time.Minute)
	r.sent("DEMO-2", time.Hour, func(k *taskmodel.Task) { k.Assignment.SeenAt = &seen })
	r.sent("DEMO-4", time.Hour, nil)
	got, _ := r.seatsDeclined()
	require.Len(t, got, 2)
	assert.True(t, got[0].Decline.Silent && got[1].Decline.Silent)
}

func TestSilent_WhoGetsNothingNew(t *testing.T) {
	const stale = orchestrator.StaleTurnAfter
	for name, c := range map[string]struct {
		session bson.M // over a turn that ended an hour ago
		ended   time.Duration
		silent  bool
		task    string
	}{
		"a turn that ended long ago":         {},
		"a turn that hangs":                  {session: bson.M{"endedAt": nil, "since": stale, "lastHook": "PostToolUse"}, silent: true},
		"opened and never used":              {session: bson.M{"endedAt": nil, "since": time.Hour, "lastHook": "SessionStart"}},
		"known by its channel only":          {session: bson.M{"endedAt": nil, "since": time.Hour}},
		"a turn a second younger than stale": {session: bson.M{"endedAt": nil, "since": stale - time.Second, "lastHook": "PostToolUse"}},
		"a silent end and nothing since":     {session: bson.M{"since": time.Hour}, ended: time.Minute, silent: true, task: "OPS-1"},
		"a tool call after the silent end":   {session: bson.M{"endedAt": nil, "since": time.Second}, ended: time.Minute},
		"repeated ends after the silent end": {session: bson.M{"since": time.Second, "restsSince": time.Hour}, ended: time.Minute, silent: true, task: "OPS-1"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			row := bson.M{}
			for k, v := range c.session {
				d, isAge := v.(time.Duration)
				switch {
				case k == "since":
					row["lastEventAt"] = r.ago(d)
					if _, hangs := c.session["endedAt"]; !hangs {
						row["endedAt"] = r.ago(d)
					}
				case isAge:
					row[k] = r.ago(d)
				default:
					row[k] = v
				}
			}
			if len(row) == 0 {
				row["lastEventAt"] = r.ago(time.Hour)
			}
			r.open("one", row)
			if c.ended > 0 { // of a task that is closed by now, in another project
				r.put("OPS-1", taskmodel.StatusDone, "", func(k *taskmodel.Task) {
					k.ProjectID = bson.NewObjectID()
					k.Refusals = []taskmodel.Refusal{{SessionID: "one", At: r.ago(c.ended), Silent: true}}
				})
			}
			all, err := r.events.Silent(r.ctx, []string{"one"}, r.now.Truncate(time.Millisecond))
			require.NoError(t, err)
			got := all["one"]
			if !c.silent {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, c.task, got.TaskKey)
		})
	}
}

// What declined leaves alone, a silent session does not lose either.
func TestSilent_WhatIsLeftAlone(t *testing.T) {
	for name, change := range map[string]func(*handRig, *taskmodel.Task){
		"on hold":   func(_ *handRig, k *taskmodel.Task) { k.Status = taskmodel.StatusHold },
		"in review": func(_ *handRig, k *taskmodel.Task) { k.Status = taskmodel.StatusReview },
		"blocked": func(r *handRig, k *taskmodel.Task) {
			k.DependsOn = []bson.ObjectID{r.todo("DEMO-3", taskmodel.StatusInProgress).ID}
		},
		"asks the owner": func(r *handRig, k *taskmodel.Task) {
			k.Questions = []taskmodel.Question{{ID: "Q1", AskedAt: r.ago(time.Hour)}}
		},
		"ran out before": func(r *handRig, k *taskmodel.Task) { k.Assignment.ExpiresAt = r.ago(time.Second) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			r.hung(time.Hour)
			r.sent("DEMO-2", time.Hour, func(k *taskmodel.Task) { change(r, k) })
			got, _ := r.seatsDeclined()
			assert.Empty(t, got)
		})
	}
}
