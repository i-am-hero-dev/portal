package wire

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

type hostedFake struct {
	ready, start error
	ended        string
	in           *runner.CommitReviewStart
	asked        int
	stopped      []bson.ObjectID
	open         string
	text         string // what an open session was asked
}

func (h *hostedFake) Ready(context.Context, *taskmodel.Task, string) error { return h.ready }
func (h *hostedFake) Start(_ context.Context, in *runner.CommitReviewStart) error {
	h.in = in
	return h.start
}
func (h *hostedFake) Ended(context.Context, bson.ObjectID) (string, error) { return h.ended, nil }
func (h *hostedFake) GetByID(context.Context, string) (*taskmodel.Task, error) {
	return &taskmodel.Task{Key: "DEMO-1"}, nil
}

func (h *hostedFake) Stop(_ context.Context, review, run bson.ObjectID, _ string) error {
	h.stopped = append(h.stopped, review, run)
	return nil
}

func (h *hostedFake) Drop(context.Context, *reaction.Record, *reaction.Attempt) error { return nil }

func (h *hostedFake) Pick(context.Context, *reaction.Record) (string, error) {
	return h.open, nil
}

func (h *hostedFake) Ask(_ context.Context, _ *reaction.Record, _ *reaction.Attempt, text string) (string, error) {
	h.asked++
	h.text = text
	return "", nil
}

func TestHostedFirst(t *testing.T) {
	f := &hostedFake{open: "codex-open"}
	h := &HostedFirst{Hosted: f, Tasks: f, Open: f}
	rec := &reaction.Record{SHA: "1a2b3c4d", OwnerID: "bob"}
	sid, err := h.Pick(t.Context(), rec)
	require.NoError(t, err)
	runID, hosted := runnermodel.CommitReviewerRun(sid)
	require.True(t, hosted)

	a := &reaction.Attempt{RunID: bson.NewObjectID(), Session: sid}
	lost, err := h.Ask(t.Context(), rec, a, "")
	require.NoError(t, err)
	assert.Empty(t, lost)
	assert.Equal(t, runID, f.in.RunID)
	assert.Equal(t, a.RunID, f.in.ReviewID, "the verdict answers this attempt")
	f.ended = "its computer went away"
	lost, err = h.Ask(t.Context(), rec, a, "")
	require.NoError(t, err)
	assert.Equal(t, f.ended, lost)
	f.start = errx.Forbidden("none left")
	lost, err = h.Ask(t.Context(), rec, a, "")
	require.NoError(t, err)
	assert.Contains(t, lost, "none left")
	f.start = errors.New("the database is away")
	_, err = h.Ask(t.Context(), rec, a, "")
	require.Error(t, err, "tried again")
	assert.Zero(t, f.asked, "no open session got a message")

	require.NoError(t, h.Drop(t.Context(), rec, a))
	assert.Equal(t, []bson.ObjectID{a.RunID, runID}, f.stopped)

	rec.Attempts = []reaction.Attempt{*a, *a}
	sid, err = h.Pick(t.Context(), rec)
	require.NoError(t, err)
	assert.Equal(t, "codex-open", sid, "two hosted ones gave no verdict")
	rec.Attempts, f.ready = nil, errx.Conflict("no computer hosts it")
	sid, err = h.Pick(t.Context(), rec)
	require.NoError(t, err)
	assert.Equal(t, "codex-open", sid)
	_, err = h.Ask(t.Context(), rec, &reaction.Attempt{Session: sid}, "")
	require.NoError(t, err)
	assert.Equal(t, 1, f.asked)

	f.open = ""
	sid, err = h.Pick(t.Context(), rec)
	require.NoError(t, err, "no computer and nobody open: an ordinary wait")
	assert.Empty(t, sid)
}

// The budget of the reviews is used up: an open session is asked, and without
// one it waits until a hosted one may start again.
func TestHostedFirst_AtTheBudget(t *testing.T) {
	stopped := &reaction.NotNow{Why: "reviews stopped", Err: errx.Conflict("reviews stopped")}
	f := &hostedFake{open: "codex-open", ready: stopped}
	h := &HostedFirst{Hosted: f, Tasks: f, Open: f}
	rec := &reaction.Record{SHA: "1a2b3c4d", OwnerID: "bob"}
	sid, err := h.Pick(t.Context(), rec)
	require.NoError(t, err)
	assert.Equal(t, "codex-open", sid)
	f.open = ""
	_, err = h.Pick(t.Context(), rec)
	var later *reaction.NotNow
	require.ErrorAs(t, err, &later)

	// Used up between Pick and Ask: no session ran, so none of its two is lost.
	f.ready, f.start = nil, stopped
	for range maxHosted + 1 {
		sid, err = h.Pick(t.Context(), rec)
		require.NoError(t, err)
		_, hosted := runnermodel.CommitReviewerRun(sid)
		require.True(t, hosted)
		a := reaction.Attempt{RunID: bson.NewObjectID(), Session: sid}
		a.Problem, err = h.Ask(t.Context(), rec, &a, "")
		require.NoError(t, err)
		assert.Contains(t, a.Problem, "reviews stopped")
		rec.Attempts = append(rec.Attempts, a)
	}
	assert.Zero(t, f.asked)
}
