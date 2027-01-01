package reaction_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/mocks"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/temporaltest"
)

// The expiry ended the attempt and its answer was lost; the commit was replaced and asked for
// again before the retry. The mocks refuse any write of that older expiry.
func TestAnOldExpiryCannotExpireARenewedReview(t *testing.T) {
	old := reaction.Attempt{RunID: bson.NewObjectID(), Model: reaction.CodexModel, Session: "codex-one"}
	s, sessions := newRenewed(t, tasktier.ReviewCodex, old), mocks.NewCodexSessions(t)
	said, room := mocks.NewSaid(t), mocks.NewTaskRoom(t)
	said.EXPECT().Reserve(mock.Anything, mock.Anything, mock.Anything).Return(true, nil)
	room.EXPECT().Request(mock.Anything, "DEMO-1", mock.Anything).Return(nil)
	env := temporaltest.NewEnv()
	var renewedAt, expiredAt time.Time
	sessions.EXPECT().Pick(mock.Anything, mock.Anything).Return("codex-one", nil)
	sessions.EXPECT().Ask(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return("", nil)
	// The activity of the new request's own expiry still runs after the cancel.
	isNew := mock.MatchedBy(func(id bson.ObjectID) bool { return id != old.RunID && !id.IsZero() })
	sessions.EXPECT().Drop(mock.Anything, mock.Anything, mock.MatchedBy(func(a *reaction.Attempt) bool { return a.RunID != old.RunID })).Return(nil).Maybe()
	s.EXPECT().EndAttempt(mock.Anything, s.r.ID, isNew, mock.Anything).Return(true, nil).Maybe()
	s.EXPECT().GiveUp(mock.Anything, s.r.ID, isNew, reaction.StateExpired, mock.Anything).Return(true, nil).Maybe()
	env.SetOnActivityStartedListener(func(info *activity.Info, _ context.Context, _ converter.EncodedValues) {
		switch {
		case info.ActivityType.Name != reaction.CodexExpireActivity:
		case renewedAt.IsZero(): // the retry of the expiry that had ended the attempt
			s.r.Attempts[0].Problem, renewedAt = "it gave no verdict in time", env.Now()
			s.comeBack()
		default: // the expiry of the new request: enough is seen
			expiredAt = env.Now()
			env.CancelWorkflow()
		}
	})
	effects := &reaction.Effects{Records: s, Said: said}
	(&reaction.Worker{Effects: effects, Codex: &reaction.Codex{Records: s, Sessions: sessions, Room: room, Effects: effects}}).Register(env)

	env.ExecuteWorkflow(reaction.CodexWorkflowName, s.input())

	assert.Equal(t, reaction.StateRequested, s.r.State)
	require.Len(t, s.r.Attempts, 1, "a new reviewer is asked")
	assert.NotEqual(t, old.RunID, s.r.Attempts[0].RunID)
	assert.GreaterOrEqual(t, expiredAt.Sub(renewedAt), reaction.CodexTime, "with a deadline of its own")
}

// The same for a Claude review: an End of an attempt before the renewal stops no new run.
func TestAnOldStepOfARenewedReviewDoesNothing(t *testing.T) {
	s, runs := newRenewed(t, tasktier.ReviewCheck, reaction.Attempt{RunID: bson.NewObjectID()}), mocks.NewRuns(t)
	s.comeBack()
	s.r.Attempts = []reaction.Attempt{{RunID: bson.NewObjectID()}} // of the new request
	env := temporaltest.NewEnv()
	runs.EXPECT().Stop(mock.Anything, s.r.TenantID, s.r.Earlier[0].RunID, mock.Anything).Return(nil) // only the one of before
	(&reaction.Worker{Reviewer: &reaction.Reviewer{Records: s, Runs: runs}, Effects: &reaction.Effects{Records: s}, Codex: &reaction.Codex{}}).Register(env)

	env.ExecuteWorkflow(reaction.WorkflowName, s.input())

	in := next(t, env)
	assert.Equal(t, 1, in.Renewals, "it goes on for the new request")
}

func TestGiveUpRefusesRunEvidenceItCannotRead(t *testing.T) {
	for _, seen := range []string{"abc", "zz23456789abcdef01234567", "000000000000000000000000", "0123456789abcdef012345678"} {
		s := newRenewed(t, tasktier.ReviewCheck)
		env := temporaltest.NewEnv()
		(&reaction.Worker{Reviewer: &reaction.Reviewer{Records: s}, Effects: &reaction.Effects{Records: s}, Codex: &reaction.Codex{}}).Register(env)
		in := s.input()
		in.Seen = seen

		env.ExecuteWorkflow(func(ctx workflow.Context) error {
			ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: time.Minute})
			return workflow.ExecuteActivity(ctx, reaction.GiveUpActivity, in, reaction.StateFailed, "why").Get(ctx, nil)
		})
		err := env.GetWorkflowError()

		require.Error(t, err, seen) // the mock refuses any write
	}
}
