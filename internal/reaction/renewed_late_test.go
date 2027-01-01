package reaction_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/mocks"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/temporaltest"
)

// An End or a Look of the workflow before, retried against the reviewer of the new request:
// the mocks refuse an end or a stop of it.
func TestALateEndOrLookLeavesTheNewReviewer(t *testing.T) {
	for _, name := range []string{reaction.EndActivity, reaction.LookActivity} {
		s := newRenewed(t, tasktier.ReviewCheck, reaction.Attempt{RunID: bson.NewObjectID()})
		s.comeBack()
		s.r.Attempts = []reaction.Attempt{{RunID: bson.NewObjectID()}}
		env := temporaltest.NewEnv()
		(&reaction.Worker{Reviewer: &reaction.Reviewer{Records: s, Runs: mocks.NewRuns(t)}, Effects: &reaction.Effects{Records: s}, Codex: &reaction.Codex{}}).Register(env)
		args := []any{s.input(), 0}
		if name == reaction.EndActivity {
			args = append(args, "late")
		}

		env.ExecuteWorkflow(func(ctx workflow.Context) error {
			ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: time.Minute})
			return workflow.ExecuteActivity(ctx, name, args...).Get(ctx, nil)
		})

		require.NoError(t, env.GetWorkflowError(), name)
		assert.Empty(t, s.r.Attempts[0].Problem, name)
	}
}

// The commit is replaced and asked for again while the run is being started: the stop came
// too early to find it, so the step that started it stops it.
func TestARunStartedAsTheReviewIsRenewedIsStopped(t *testing.T) {
	s, runs := newRenewed(t, tasktier.ReviewCheck, reaction.Attempt{RunID: bson.NewObjectID()}), mocks.NewRuns(t)
	run := s.r.Attempts[0].RunID
	runs.EXPECT().Start(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, *reaction.Record, *reaction.Attempt) error { s.comeBack(); return nil })
	runs.EXPECT().Stop(mock.Anything, s.r.TenantID, run, mock.Anything).Return(nil).Once()
	v := &reaction.Reviewer{Records: s, Runs: runs}

	_, err := v.Begin(reaction.ForRenewal(t.Context(), 0), s.r.ID, 0)

	require.Error(t, err)
}

func TestACodexRequestSentAsTheReviewIsRenewedIsDropped(t *testing.T) {
	old := reaction.Attempt{RunID: bson.NewObjectID(), Model: reaction.CodexModel, Session: "codex-one"}
	s, sessions := newRenewed(t, tasktier.ReviewCodex, old), mocks.NewCodexSessions(t)
	sessions.EXPECT().Ask(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, *reaction.Record, *reaction.Attempt, string) (string, error) {
			s.comeBack()
			return "", nil
		})
	sessions.EXPECT().Drop(mock.Anything, mock.Anything, mock.MatchedBy(func(a *reaction.Attempt) bool { return a.RunID == old.RunID })).Return(nil).Once()
	c := &reaction.Codex{Records: s, Sessions: sessions}

	_, err := c.Look(reaction.ForRenewal(t.Context(), 0), s.r.ID)

	require.Error(t, err)
}
