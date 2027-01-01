//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// No session can take the back: every look names it until a run that finished was told.
func TestWake_ABackThatNobodyGot(t *testing.T) {
	r := newFreed(t, "one") // it is not open
	k := r.back("DEMO-81", "")
	r.skip += freedLater
	events := r.lost()
	assert.NotNil(t, freedFind(events, model.EventVerdict, "DEMO-81"))
	assert.Equal(t, 1, canStart(events, "DEMO-81"))

	r.skip += freedLater
	assert.Equal(t, 1, canStart(r.look(), "DEMO-81"), "that run was lost")
	r.review("DEMO-83")
	r.skip += freedLater
	assert.Zero(t, canStart(r.look(), "DEMO-81"), "the run before was told")

	r.open("one", nil)
	r.give(k, "one")
	assert.Zero(t, r.next("DEMO-82"))
}

// The session that has the back is named, and it is nothing to start.
func TestWake_ABackWhoseAuthorIsAway(t *testing.T) {
	r := newFreed(t, "author", "one")
	r.open("author", nil)
	r.open("one", nil)
	k := r.back("DEMO-81", "author")
	r.give(k, "one")
	r.skip += freedLater
	events := r.look()
	verdict := freedFind(events, model.EventVerdict, "DEMO-81")
	require.NotNil(t, verdict)
	assert.Equal(t, "one", verdict.AssignedTo)
	assert.Zero(t, canStart(events, "DEMO-81"))
}

// The run that was told of the back heard that it waits. When the wait is over and no
// session can take it, the next run is told.
func TestWake_ABackWhoseHoldEnded(t *testing.T) {
	for name, tc := range map[string]struct {
		author     string
		open, away bool
	}{
		"nobody is there": {author: "author"}, "its author is unknown": {},
		"a session takes it": {author: "author", open: true}, "only its author may get it, who is away": {author: "one", open: true, away: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFreed(t, "one")
			k := r.back("DEMO-81", tc.author)
			r.change(k, bson.M{"status": taskmodel.StatusHold, "heldFrom": taskmodel.StatusInProgress, "heldLog": bson.A{taskmodel.HeldChange{At: r.at()}}})
			r.review("DEMO-82")
			r.skip += freedLater
			events := r.look()
			verdict := freedFind(events, model.EventVerdict, "DEMO-81")
			require.NotNil(t, verdict)
			assert.True(t, verdict.OnHold)
			assert.Zero(t, canStart(events, "DEMO-81"))

			if tc.open {
				r.open("one", nil)
			}
			now := r.at()
			r.change(k, bson.M{"status": taskmodel.StatusInProgress, "heldFrom": "", "heldLog": bson.A{taskmodel.HeldChange{At: now.Add(-time.Minute)}, taskmodel.HeldChange{At: now, Ended: true}}})
			if tc.open && !tc.away {
				r.give(k, "one")
			}
			r.skip += freedLater
			events = r.look()
			if tc.open {
				assert.Zero(t, canStart(events, "DEMO-81"))
				assert.Empty(t, noisy(events), "no run: a session has it, or a run could give it to nobody")
				return
			}
			assert.Equal(t, 1, canStart(events, "DEMO-81"))
		})
	}
}

func TestWake_ABackThatWasHandedOut(t *testing.T) {
	r := newFreed(t, "one")
	r.open("one", nil)
	k := r.back("DEMO-81", "")
	r.give(k, "one")
	r.skip += freedLater
	events := r.look()
	verdict := freedFind(events, model.EventVerdict, "DEMO-81")
	require.NotNil(t, verdict)
	assert.Equal(t, "one", verdict.AssignedTo)
	assert.Zero(t, canStart(events, "DEMO-81"))
}

// The only session is at work and gave this one away: it can be started, as a free back.
func TestWake_ABackThatNobodyGotIsNotQueued(t *testing.T) {
	r := newFreed(t, "one")
	r.open("one", bson.M{"taskID": bson.NewObjectID()})
	k := r.back("DEMO-81", "")
	r.change(k, bson.M{"refusals": []taskmodel.Refusal{{SessionID: "one", At: r.at()}}})
	r.skip += freedLater
	events := r.look()
	require.Equal(t, 1, canStart(events, "DEMO-81"))
	ready := freedFind(events, model.EventReady, "DEMO-81")
	assert.True(t, ready.Unheld)
	assert.False(t, ready.FreeAfter.IsZero(), "a back waits behind nobody's work")
}

// A step back of the status without a verdict: iamhero does not hand that out.
func TestWake_AStatusStepBackWithNobody(t *testing.T) {
	r := newFreed(t)
	r.stepped("DEMO-81", taskmodel.StatusReview, taskmodel.StatusInProgress, "bob")
	r.skip += freedLater
	events := r.look()
	assert.NotNil(t, freedFind(events, model.EventBack, "DEMO-81"))
	assert.Equal(t, 1, canStart(events, "DEMO-81"))
}
