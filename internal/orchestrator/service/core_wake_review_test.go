package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A reviewer that ends its turn gets the next review at once, not at the heartbeat, and the
// run keeps that it was told, which is how the next look knows.
func TestWake_AReviewerIsFree(t *testing.T) {
	s := newWakes(t)
	s.happen(model.Event{Kind: model.EventReviewer, TaskKey: "DEMO-2", SessionID: "rev"})
	s.skip += 5 * time.Second
	s.wake()
	require.Len(t, s.texts, 2, "within seconds")
	assert.Contains(t, s.woke(), "session rev, which reviews, is free, and DEMO-2 waits for a review")
	assert.Contains(t, s.newest().Log.Woke, model.Reason{Kind: model.EventReviewer, TaskKey: "DEMO-2", Who: "rev"})
}

// A hand-over to a reviewer that has been free for a while is one event, and
// waits for the others of its minute.
func TestWake_AHandOverToAFreeReviewer(t *testing.T) {
	s := newWakes(t)
	s.happen(coreReview("DEMO-2"))
	s.skip += 5 * time.Second
	s.wake()
	require.Len(t, s.texts, 1, "not at once")
	s.next()
	require.Len(t, s.texts, 2)
	assert.NotContains(t, s.woke(), "session rev")
}

// Codex holds on a prompt of iamhero: the message says who has to answer it.
func TestWake_APromptThatCodexHolds(t *testing.T) {
	s := newWakes(t)
	e := coreEvent(model.EventPosition, "DEMO-2")
	e.Undecided = &model.Undecided{CommentID: "c1", By: "iamhero", Waits: "Claude"}
	assert.Contains(t, coreTold(s, e), "a decision of iamhero in comment c1 that waits for an answer of Claude")
	s.end(true)
	why := coreTold(s, coreEvent(model.EventPosition, "DEMO-2"))
	assert.Contains(t, why, "DEMO-2 has an answer to a decision in its comments")
	assert.NotContains(t, why, "waits for an answer")
}

func TestWake_RoundsThatDoNotConverge(t *testing.T) {
	s := newWakes(t)
	apart := model.Event{Kind: model.EventVerdict, TaskKey: "DEMO-2", Detail: taskmodel.ReviewBack, Rounds: []int{2, 1, 3}}
	same := model.Event{Kind: model.EventVerdict, TaskKey: "DEMO-3", Detail: taskmodel.ReviewBack, Status: taskmodel.StatusInProgress}
	why := coreTold(s, apart, same)
	assert.Contains(t, why, "DEMO-2 got a review verdict: back, and the rounds do not converge: 3 backs in a row with 2, 1, 3 points, after the first one only new points")
	assert.Contains(t, why, "DEMO-3 got a review verdict: back (now")
}
