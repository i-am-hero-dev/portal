package mcpserver_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// starts expects a reading to be recorded for the session that match accepts.
func (g *gateToolRig) starts(match func(sessionID string) bool) *taskmodel.Reading {
	r := &taskmodel.Reading{}
	g.reader.EXPECT().Start(mock.Anything, mock.Anything, mock.Anything, mock.MatchedBy(match), time.Duration(0)).
		RunAndReturn(func(_ context.Context, t *taskmodel.Task, id bson.ObjectID, sid string, _ time.Duration) (*taskmodel.Reading, error) {
			*r = taskmodel.Reading{ID: id, SessionID: sid, Hash: t.TextHash(), ExpiresAt: utc.Now().Add(time.Hour)}
			return r, nil
		}).Once()
	return r
}

func hosted(sessionID string) bool { _, ok := runnermodel.CommitReviewerRun(sessionID); return ok }

func readArgs(more map[string]any) map[string]any {
	args := map[string]any{"task_key": "WORK-1", "kind": "task", "reviewer": "Codex"}
	for k, v := range more {
		args[k] = v
	}
	return args
}

// start_review with kind task starts a hosted session on the recorded reading, and stops
// the one that was still reading an older text.
func TestMCP_ReadingByAHostedSession(t *testing.T) {
	old := bson.NewObjectID()
	for name, c := range map[string]struct {
		outcome string
		stops   bool
	}{"the older one still reads": {"", true}, "the older one has answered": {taskmodel.ReadingReady, false}} {
		t.Run(name, func(t *testing.T) {
			g := newGateToolRig(t)
			g.work.Reading = &taskmodel.Reading{ID: bson.NewObjectID(), SessionID: runnermodel.CommitReviewer(old), Outcome: c.outcome}
			r := g.starts(hosted)
			g.hosted.EXPECT().Start(mock.Anything, mock.MatchedBy(func(in *runner.CommitReviewStart) bool {
				return in.Reading == r.ID && runnermodel.CommitReviewer(in.RunID) == r.SessionID && in.SHA == "" && in.Task.Key == "WORK-1"
			})).Return(nil).Once()
			if c.stops {
				g.hosted.EXPECT().Stop(mock.Anything, g.work.Reading.ID, old, mock.Anything).Return(nil).Once()
			}
			g.start()
			assert.Contains(t, g.must("start_review", readArgs(nil)), "send no message")
		})
	}
}

// A reading that the service refuses starts nobody; a reader that cannot start is told to
// the service, which keeps why.
func TestMCP_ReadingNotStarted(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		g := newGateToolRig(t)
		g.reader.EXPECT().Start(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, errx.Conflict("WORK-1 is parked")).Once()
		g.start()
		assert.Contains(t, g.refused("start_review", readArgs(nil)), "is parked")
	})
	t.Run("no computer", func(t *testing.T) {
		g := newGateToolRig(t)
		away := errx.Conflict("no computer of yours is on")
		r := g.starts(hosted)
		g.hosted.EXPECT().Start(mock.Anything, mock.Anything).Return(away).Once()
		g.reader.EXPECT().NotStarted(mock.Anything, mock.Anything, mock.MatchedBy(func(id bson.ObjectID) bool { return id == r.ID }), away).Return(nil).Once()
		g.start()
		assert.Contains(t, g.refused("start_review", readArgs(nil)), "no computer of yours is on")
	})
}

// An open session is asked only when the project lists it for reviews and it is Codex; it
// is told the reading and which text to judge. An unsent question ends the reading.
func TestMCP_ReadingByAnOpenSession(t *testing.T) {
	rig := func(t *testing.T) *gateToolRig {
		g := newGateToolRig(t)
		g.listsReviewers("codex-0199-ab", "s-codex")
		return g
	}
	t.Run("not Codex", func(t *testing.T) {
		g := rig(t)
		g.start()
		assert.Contains(t, g.refused("start_review", readArgs(map[string]any{"session_id": "s-codex"})), "is no Codex session that reviews")
	})
	t.Run("asked", func(t *testing.T) {
		g := rig(t)
		r := g.starts(func(sid string) bool { return sid == "codex-0199-ab" })
		g.queues("codex-0199-ab", func(_ context.Context, text string) error {
			assert.Contains(t, text, "reading_id "+r.ID.Hex())
			assert.Contains(t, text, "text_review.text")
			return nil
		})
		g.start()
		assert.Contains(t, g.must("start_review", readArgs(map[string]any{"session_id": "codex-0199-ab"})), "iamhero asked the session")
	})
	t.Run("the message fails", func(t *testing.T) {
		g := rig(t)
		r := g.starts(func(string) bool { return true })
		g.queues("codex-0199-ab", func(context.Context, string) error { return errors.New("queue is down") })
		g.reader.EXPECT().NotStarted(mock.Anything, mock.Anything, mock.MatchedBy(func(id bson.ObjectID) bool { return id == r.ID }), mock.Anything).Return(nil).Once()
		g.start()
		g.refused("start_review", readArgs(map[string]any{"session_id": "codex-0199-ab"}))
	})
}

// While a text is read, get_task shows the reader the text as it was when the reading
// started, also after an edit.
func TestMCP_GetTaskShowsTheTextThatIsRead(t *testing.T) {
	g := newGateToolRig(t)
	g.work.Description = "the second scope"
	g.work.Reading = &taskmodel.Reading{ID: bson.NewObjectID(), Hash: "older", Text: "Title: work task\n\nthe first scope", SessionID: "codex-1", ExpiresAt: utc.Now().Add(time.Hour)}
	g.start()
	v := g.view("WORK-1")
	require.NotNil(t, v.TextReview)
	assert.Contains(t, v.TextReview.Text, "the first scope")
	assert.NotContains(t, v.TextReview.Text, "the second scope")
}

// end_review with the reading_id ends the reading and stops its hosted session.
func TestMCP_ReadingEndedByHand(t *testing.T) {
	g := newGateToolRig(t)
	run := bson.NewObjectID()
	g.work.Reading = &taskmodel.Reading{ID: bson.NewObjectID(), SessionID: runnermodel.CommitReviewer(run)}
	g.reader.EXPECT().Cancel(mock.Anything, mock.Anything, g.work.Reading.ID, "somebody ended it", false).Return(nil).Once()
	g.hosted.EXPECT().Stop(mock.Anything, g.work.Reading.ID, run, mock.Anything).Return(nil).Once()
	g.start()
	g.must("end_review", map[string]any{"task_key": "WORK-1", "review_id": g.work.Reading.ID.Hex()})
}
