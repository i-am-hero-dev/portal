package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/internal/runner"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
)

// The wake offers only what the hand-out would give; a text that has to be read gets a
// line of its own.
func TestWake_AnUnreadTextIsNotSaidToBeReady(t *testing.T) {
	w := newTurnWorld(t)
	delete(w.live, w.runs[0].RunID)
	out := mocks.NewHandOuts(t)
	w.cfg.HandOuts = out
	var err error
	w.svc, err = service.New(w.cfg)
	require.NoError(t, err)
	refusals := map[string]error{
		"DEMO-2": taskread.NewTextWait(false, "not read"),
		"DEMO-3": nil, // its review is ready and current
		"DEMO-4": taskread.NewTextWait(true, "being read"),
	}
	for key := range refusals {
		w.tasks.EXPECT().GetByKey(mock.Anything, key).Return(&taskmodel.Task{Key: key}, nil)
		w.events = append(w.events, model.Event{Kind: model.EventReady, TaskKey: key, Unheld: true, At: w.now.Add(-2 * time.Minute)})
	}
	out.EXPECT().MayStart(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, task *taskmodel.Task) error {
		if refused := refusals[task.Key]; refused != nil {
			return orchestrator.ErrTakenMeanwhile.Wrap(refused) // as the hand-out says it
		}
		return nil
	})
	out.EXPECT().Able(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	out.EXPECT().OpenReviewers(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	out.EXPECT().MayReview(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	// The looks of the hand-out find nothing to do.
	w.stored.EXPECT().Declined(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, time.Time{}, nil).Maybe()
	w.stored.EXPECT().CriticalOpen(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	w.stored.EXPECT().UnheldBacks(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	w.stored.EXPECT().EndLook(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	w.stored.EXPECT().UnsentWork(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	w.set.HandOut = model.HandOutOff
	w.own.EXPECT().Ready(mock.Anything, w.set.ProjectID).Return(nil)
	var prompt string
	w.own.EXPECT().StartOrchestrator(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *runner.OrchestratorStart) error {
		prompt, w.live[in.ID] = in.Prompt, true
		return nil
	})
	w.wake(t)
	assert.Contains(t, prompt, "DEMO-2 needs its text read before anybody gets it: start_review with kind task")
	assert.NotContains(t, prompt, "DEMO-2 can be started")
	assert.Contains(t, prompt, "DEMO-3 can be started now")
	assert.Contains(t, prompt, "DEMO-4 waits for the review of its text")
	assert.NotContains(t, prompt, "DEMO-4 can be started")
}
