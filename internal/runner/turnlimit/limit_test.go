package turnlimit_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/turnlimit"
	"iamhero.dev/internal/runner/turnlimit/mocks"
)

var (
	now     = time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	errAway = errors.New("no database")
)

// ignored is a silent run whose computer did not answer the stop in five minutes.
func ignored() *model.Run {
	asked := now.Add(-model.StopIgnoredAfter)
	r := &model.Run{ID: bson.NewObjectID(), TenantID: "t", State: model.RunRunning, Mode: model.ModeAuto, TokenState: model.TokenIssued, CancelRequested: true}
	r.Orchestrator = &model.OrchestratorJob{OverdueAt: &asked, TimedOut: true, Silent: true}
	return r
}

// Each step can fail. The run is live as long as it is not closed, so the next check, of the
// wake or of the workflow, goes on where this one stopped.
func TestCheck_AFaultLeavesTheRunToTheNextCheck(t *testing.T) {
	revoked := bson.D{{Key: "tokenState", Value: model.TokenRevoked}}
	for name, c := range map[string]struct{ revoke, set, end error }{
		"the token is not revoked": {revoke: errAway},
		"that is not written down": {set: errAway},
		"the run cannot be closed": {end: errAway},
	} {
		t.Run(name, func(t *testing.T) {
			r, runs, tokens, claims := ignored(), mocks.NewRuns(t), mocks.NewTokens(t), mocks.NewClaims(t)
			told := 0
			l := &turnlimit.Limit{Runs: runs, Tokens: tokens, Claims: claims, Now: func() time.Time { return now }, Announce: func(context.Context, *model.Run) { told++ }}
			tokens.EXPECT().RevokeRun(mock.Anything, "t", r.ID.Hex(), now).Return(c.revoke).Once()
			if c.revoke == nil {
				runs.EXPECT().Set(mock.Anything, "t", r.ID, revoked).Return(c.set).Once()
			}
			if c.end != nil {
				runs.EXPECT().CloseOverdue(mock.Anything, r, model.OrchestratorSilentNotEnded, now).Return(false, c.end).Once()
			}
			did, err := l.Check(t.Context(), r)
			require.ErrorIs(t, err, errAway)
			require.Zero(t, did)
			require.Zero(t, told)

			tokens.EXPECT().RevokeRun(mock.Anything, "t", r.ID.Hex(), now).Return(nil).Once()
			runs.EXPECT().Set(mock.Anything, "t", r.ID, revoked).Return(nil).Once()
			runs.EXPECT().CloseOverdue(mock.Anything, r, model.OrchestratorSilentNotEnded, now).Return(true, nil).Once()
			claims.EXPECT().ReleaseRunClaims(mock.Anything, r).Return(errAway).Once()
			did, err = l.Check(t.Context(), r)
			require.NoError(t, err)
			assert.Equal(t, turnlimit.Did{Why: model.OrchestratorSilentNotEnded, Closed: true, Claims: errAway}, did, "its claims do not hold the place")
			assert.Equal(t, 1, told)
		})
	}
}

// The other check was first: its claims are not freed twice, and nobody is told twice.
func TestCheck_ClosedByTheOtherOne(t *testing.T) {
	r, runs := ignored(), mocks.NewRuns(t)
	r.TokenState = model.TokenRevoked
	runs.EXPECT().CloseOverdue(mock.Anything, r, model.OrchestratorSilentNotEnded, now).Return(false, nil)
	l := &turnlimit.Limit{Runs: runs, Tokens: mocks.NewTokens(t), Claims: mocks.NewClaims(t), Now: func() time.Time { return now }}
	did, err := l.Check(t.Context(), r)
	require.NoError(t, err)
	assert.Zero(t, did)
}

func TestCheck_NoOrchestrator(t *testing.T) {
	did, err := (&turnlimit.Limit{}).Check(t.Context(), &model.Run{State: model.RunRunning})
	require.NoError(t, err)
	assert.Zero(t, did)
}
