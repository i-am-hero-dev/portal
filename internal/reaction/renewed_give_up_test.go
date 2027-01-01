package reaction_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/mocks"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/temporaltest"
)

// renewed is a record that the store holds as r. comeBack is what Store.Request leaves when
// the commit was replaced and asked for again: no attempt, the old ones put aside.
type renewed struct {
	*mocks.Records
	r reaction.Record
}

func (s *renewed) comeBack() {
	s.r.Earlier, s.r.Attempts = append(s.r.Earlier, s.r.Attempts...), nil
	s.r.Renewals++
}

func newRenewed(t *testing.T, review string, attempts ...reaction.Attempt) *renewed {
	s := &renewed{Records: mocks.NewRecords(t), r: reaction.Record{
		ID: bson.NewObjectID(), TenantID: "alice", TaskKey: "DEMO-1", Repo: "acme/shop", SHA: "1111111111",
		Review: review, Holds: tasktier.HoldsBoth, State: reaction.StateRequested, Attempts: attempts,
	}}
	s.EXPECT().Get(mock.Anything, s.r.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*reaction.Record, error) {
		got := s.r
		got.Attempts = append([]reaction.Attempt(nil), s.r.Attempts...)
		return &got, nil
	}).Maybe()
	s.EXPECT().AddAttempt(mock.Anything, s.r.ID, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ bson.ObjectID, _ int, a *reaction.Attempt) (bool, error) {
			s.r.Attempts = append(s.r.Attempts, *a)
			return true, nil
		}).Maybe()
	return s
}

// refused is the give up that the store refuses: the reviewer it was judged by is put aside.
func (s *renewed) refused(t *testing.T, state string) {
	s.EXPECT().GiveUp(mock.Anything, s.r.ID, mock.Anything, state, mock.Anything).RunAndReturn(
		func(_ context.Context, _, seen bson.ObjectID, _, _ string) (bool, error) {
			require.NotEmpty(t, s.r.Earlier)
			assert.Equal(t, s.r.Earlier[len(s.r.Earlier)-1].RunID, seen, "the last reviewer that was ended")
			return false, nil
		}).Once()
}

func (s *renewed) input() reaction.Input {
	return reaction.Input{TenantID: s.r.TenantID, ID: s.r.ID.Hex()}
}

// next is the input of the execution that follows one that ended by continuing as new.
func next(t *testing.T, env *testsuite.TestWorkflowEnvironment) reaction.Input {
	t.Helper()
	var anew *workflow.ContinueAsNewError
	require.ErrorAs(t, env.GetWorkflowError(), &anew)
	var in reaction.Input
	require.NoError(t, converter.GetDefaultDataConverter().FromPayloads(anew.Input, &in))
	return in
}

// The last reviewer has ended; before the give up the commit is replaced and comes back.
func TestAReviewThatComesBackBeforeTheGiveUpGetsANewReviewer(t *testing.T) {
	s, runs, authors := newRenewed(t, tasktier.ReviewCheck), mocks.NewRuns(t), mocks.NewAuthorsOf(t)
	authors.EXPECT().Authors(mock.Anything, mock.Anything).
		Return(reaction.Authors{Main: []string{"claude-opus-5-6"}}, nil)
	env := temporaltest.NewEnv()
	var started []bson.ObjectID
	runs.EXPECT().Start(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ *reaction.Record, a *reaction.Attempt) error {
		started = append(started, a.RunID)
		if len(started) > reaction.MaxAttempts { // the new reviewer is at it: enough is seen
			env.CancelWorkflow()
		}
		return nil
	})
	runs.EXPECT().Ended(mock.Anything, mock.Anything, mock.Anything).Return("its run ended", nil)
	runs.EXPECT().Stop(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
	s.EXPECT().EndAttempt(mock.Anything, s.r.ID, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _, runID bson.ObjectID, problem string) (bool, error) {
			s.r.Attempts[len(s.r.Attempts)-1].Problem = problem
			return true, nil
		})
	s.refused(t, reaction.StateFailed)
	k := &reaction.Worker{
		Reviewer: &reaction.Reviewer{Records: s, Authors: authors, Runs: runs},
		Effects:  &reaction.Effects{Records: s},
		Codex:    &reaction.Codex{},
	}
	k.Register(env)
	env.SetOnActivityStartedListener(func(info *activity.Info, _ context.Context, _ converter.EncodedValues) {
		if info.ActivityType.Name == reaction.GiveUpActivity {
			s.comeBack()
			env.SignalWorkflow(reaction.LaunchSignal, nil) // as the request for the commit does
		}
	})
	env.ExecuteWorkflow(reaction.WorkflowName, s.input())
	in := next(t, env)

	env = temporaltest.NewEnv()
	k.Register(env)
	env.ExecuteWorkflow(reaction.WorkflowName, in) // it learns that the request is a new one
	in = next(t, env)

	env = temporaltest.NewEnv()
	k.Register(env)
	env.ExecuteWorkflow(reaction.WorkflowName, in)
	require.Len(t, started, reaction.MaxAttempts+1)
	assert.NotContains(t, started[:reaction.MaxAttempts], started[reaction.MaxAttempts], "a run of its own")
	assert.Len(t, s.r.Earlier, reaction.MaxAttempts, "the old reviewers stay put aside")
}

func TestACodexReviewThatComesBackBeforeItExpiresAsksAgain(t *testing.T) {
	old := reaction.Attempt{RunID: bson.NewObjectID(), Model: reaction.CodexModel, Session: "codex-one"}
	s, sessions := newRenewed(t, tasktier.ReviewCodex, old), mocks.NewCodexSessions(t)
	said, room := mocks.NewSaid(t), mocks.NewTaskRoom(t)
	said.EXPECT().Reserve(mock.Anything, mock.Anything, mock.Anything).Return(true, nil)
	room.EXPECT().Request(mock.Anything, "DEMO-1", mock.Anything).Return(nil)
	env := temporaltest.NewEnv()
	var asked []bson.ObjectID
	sessions.EXPECT().Pick(mock.Anything, mock.Anything).Return("codex-one", nil)
	sessions.EXPECT().Ask(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ *reaction.Record, a *reaction.Attempt, _ string) (string, error) {
			asked = append(asked, a.RunID)
			if a.RunID != old.RunID {
				env.CancelWorkflow()
			}
			return "", nil
		})
	// The commit comes back while the old request is dropped, so there is no attempt to end.
	sessions.EXPECT().Drop(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, *reaction.Record, *reaction.Attempt) error {
			s.comeBack()
			env.SignalWorkflow(reaction.LaunchSignal, nil)
			return nil
		}).Once()
	sessions.EXPECT().Drop(mock.Anything, mock.Anything, mock.Anything).Return(nil).Once() // again, by the step that learns it
	s.EXPECT().EndAttempt(mock.Anything, s.r.ID, old.RunID, mock.Anything).Return(false, nil).Once()
	s.refused(t, reaction.StateExpired)
	effects := &reaction.Effects{Records: s, Said: said}
	k := &reaction.Worker{Effects: effects, Codex: &reaction.Codex{Records: s, Sessions: sessions, Room: room, Effects: effects}}
	k.Register(env)
	env.ExecuteWorkflow(reaction.CodexWorkflowName, s.input())
	in := next(t, env)

	env = temporaltest.NewEnv()
	k.Register(env)
	env.ExecuteWorkflow(reaction.CodexWorkflowName, in)
	assert.NotEqual(t, old.RunID, asked[len(asked)-1], "a new request")
	require.Len(t, s.r.Attempts, 1)
	assert.Equal(t, []reaction.Attempt{old}, s.r.Earlier)
}
