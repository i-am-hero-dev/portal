package reaction

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
)

// The push comes while the reviewer is being started: the stop finds no run yet.
func TestStop_WhileTheReviewerIsStarted(t *testing.T) {
	d, dropped := codexDesk(tasktier.HoldsBoth, "codex-one"), 0
	sessions := NewMockCodexSessions(t)
	sessions.EXPECT().Pick(mock.Anything, mock.Anything).RunAndReturn(d.Pick).Maybe()
	sessions.EXPECT().Ask(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, r *Record, a *Attempt, text string) (string, error) {
			if err := replaceNow(d, a); err != nil {
				return "", err
			}
			return d.Ask(ctx, r, a, text)
		})
	sessions.EXPECT().Drop(mock.Anything, mock.Anything, mock.Anything).Run(func(context.Context, *Record, *Attempt) { dropped++ }).Return(nil)
	step, err := (&Codex{Records: d, Sessions: sessions, Room: d, Effects: &Effects{Records: d, Said: d}}).Look(t.Context(), d.r.ID)
	require.NoError(t, err)
	assert.Equal(t, Over, step.Outcome)
	assert.Equal(t, 1, dropped, "the run that was started after the stop")

	d = newDesk(tasktier.HoldsBoth)
	runs := NewMockRuns(t)
	runs.EXPECT().Start(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, r *Record, a *Attempt) error {
		return errors.Join(replaceNow(d, a), d.Start(ctx, r, a))
	})
	runs.EXPECT().Stop(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(d.Stop)
	step, err = (&Reviewer{Records: d, Authors: d, Runs: runs}).Begin(t.Context(), d.r.ID, 0)
	require.NoError(t, err)
	assert.Equal(t, Over, step.Outcome)
	assert.Equal(t, []bson.ObjectID{d.r.Attempts[0].RunID}, d.stopped)
}

// replaceNow has the record replaced, and its attempt ended, right before the run is there.
func replaceNow(d *desk, a *Attempt) error {
	d.r.Stale = true
	_, err := d.EndAttempt(context.Background(), d.r.ID, a.RunID, replacedBy)
	return err
}

// The workflow of the old review stops it as well. When it cannot, the attempt stays open,
// so nobody takes the review for stopped.
func TestEnd_OfAReplacedReviewStopsTheRunFirst(t *testing.T) {
	tk := demoTask()
	old := running(tk.ID, tasktier.ReviewCheck, shaA)
	old.Stale = true
	h := &halt{world: &world{stored: []*Record{old}}, fails: "drop"}
	require.Error(t, h.stopper().Reviewer.End(t.Context(), old.ID, 0, replacedBy))
	assert.True(t, old.stopping())
	h.fails = ""
	require.NoError(t, h.stopper().Reviewer.End(t.Context(), old.ID, 0, replacedBy))
	assert.Equal(t, stopped[:3], h.did)
}
