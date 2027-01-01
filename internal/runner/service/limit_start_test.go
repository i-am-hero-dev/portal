package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// endpoints says whether the project has a model endpoint of its own.
func endpoints(t *testing.T, own bool) *svcmocks.EndpointStore {
	t.Helper()
	m := svcmocks.NewEndpointStore(t)
	found, err := &model.Endpoint{}, error(nil)
	if !own {
		found, err = nil, storage.ErrNoEndpoint
	}
	m.EXPECT().ForProject(mock.Anything, "alice", mock.Anything, mock.Anything).Return(found, err).Maybe()
	return m
}

func TestClaudeLogins_NoStartAtTheLimit(t *testing.T) {
	ctx := tenant.Set(t.Context(), "alice")
	at := time.Date(2026, 5, 4, 20, 0, 0, 0, time.UTC)
	project, rn := bson.NewObjectID(), &model.Runner{ID: bson.NewObjectID()}
	store := newRunDesk(t)
	logins := &ClaudeLogins{Limits: store.store, Endpoints: endpoints(t, false), Now: utc.Now}
	require.NoError(t, logins.free(ctx, project, rn))
	assert.Equal(t, model.Login{RunnerID: rn.ID}, store.asked)

	store.limit = &model.Run{Limit: &model.LimitWait{At: at, Until: at.Add(time.Hour)}}
	err := logins.free(ctx, project, rn)
	var later *reaction.NotNow
	require.ErrorAs(t, err, &later, "an automatic review waits and is not given up")
	var refused *errx.Error
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, errx.KindConflict, refused.Kind())
	assert.Contains(t, err.Error(), "waiting for the limit reset at 21:00 UTC")

	logins.Endpoints = endpoints(t, true)
	require.Error(t, logins.free(ctx, project, rn))
	assert.Equal(t, &project, store.asked.EndpointOf)
	assert.Equal(t, "alice", store.asked.EndpointBy)
	require.NoError(t, (*ClaudeLogins)(nil).free(ctx, project, rn))
}

func TestReviewRuns_PausedAtTheLimit(t *testing.T) {
	at := utc.Now()
	store := newRunDesk(t)
	store.run = &model.Run{State: model.RunRunning, Limit: &model.LimitWait{At: at, Until: at.Add(time.Hour)}}
	s := &ReviewRuns{Runs: store.store, Now: utc.Now}
	_, err := s.Ended(t.Context(), "alice", bson.NewObjectID())
	require.ErrorIs(t, err, reaction.ErrPaused)
	queued := &model.Run{State: model.RunQueued}
	queued.Held, store.run = store.run.Limit, queued
	_, err = s.Ended(t.Context(), "alice", bson.NewObjectID())
	require.ErrorIs(t, err, reaction.ErrPaused, "no computer may take it now")
	queued.State = model.RunRunning
	why, err := s.Ended(t.Context(), "alice", bson.NewObjectID())
	require.NoError(t, err)
	require.Empty(t, why)
	store.run = &model.Run{State: model.RunRunning, Limit: queued.Held}
	store.run.Limit.EndedAt = &at
	why, err = s.Ended(t.Context(), "alice", bson.NewObjectID())
	require.NoError(t, err)
	require.Empty(t, why)
}

// An agent does not start a run that would only wait; a person may.
func TestRuns_AnAgentDoesNotStartAtTheLimit(t *testing.T) {
	at, rn := time.Date(2026, 5, 4, 20, 0, 0, 0, time.UTC), bson.NewObjectID()
	store := newRunDesk(t)
	store.limit = &model.Run{Limit: &model.LimitWait{At: at, Until: at.Add(time.Hour)}}
	s := &Runs{cfg: RunConfig{Runs: store.store}, timeFn: utc.Now}
	r := &model.Run{TenantID: "alice", Mode: model.ModeAuto, Pipeline: model.CodexPipeline, PinnedRunnerID: &rn}
	r.ByAgent = true
	require.ErrorContains(t, s.agentMayStart(t.Context(), bson.NewObjectID(), r), "waiting for the limit reset at 21:00 UTC")
	assert.Equal(t, model.Login{RunnerID: rn, Codex: true}, store.asked)
	r.PinnedRunnerID = nil
	require.NoError(t, s.agentMayStart(t.Context(), bson.NewObjectID(), r), "it waits in the queue, see TestLease_")
	r.PinnedRunnerID, r.ByAgent = &rn, false
	require.NoError(t, s.agentMayStart(t.Context(), bson.NewObjectID(), r))
}

// waitingRun keeps what is set on a waiting run.
func waitingRun(t *testing.T, run *model.Run) *mocks.RunStorage {
	t.Helper()
	m := mocks.NewRunStorage(t)
	m.EXPECT().Set(mock.Anything, run.TenantID, run.ID, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ bson.ObjectID, set bson.D) error {
		for _, e := range set {
			switch at := e.Value.(time.Time); e.Key {
			case model.LimitReviewField:
				run.Limit.ReviewUntil = at
			case "tokenExpiresAt":
				run.TokenExpiresAt = &at
			}
		}
		return nil
	})
	return m
}

// keeps is the review hold and the run token that a waiting run extends.
type keeps struct {
	holds  *svcmocks.ReviewHolds
	tokens struct {
		*svcmocks.RunTokens
		*svcmocks.RunTokenExtender
	}
	fail             error
	until            time.Time
	reviews, renewed int
}

func newKeeps(t *testing.T, now func() time.Time) *keeps {
	t.Helper()
	k := &keeps{holds: svcmocks.NewReviewHolds(t)}
	k.tokens.RunTokens, k.tokens.RunTokenExtender = svcmocks.NewRunTokens(t), svcmocks.NewRunTokenExtender(t)
	k.holds.EXPECT().ExtendReviewHold(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _, _ bson.ObjectID, until time.Time) error {
			k.reviews++
			if k.fail == nil {
				k.until = until
			}
			return k.fail
		})
	k.tokens.RunTokenExtender.EXPECT().ExtendRun(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, string, string) (time.Time, error) {
			k.renewed++
			return now().Add(apitoken.RunTokenTTL), k.fail
		})
	return k
}

// Three days until the reset: the review stays, a failed write is made up for by the
// next heartbeat, and the key of the run never comes near its end.
func TestRuns_AReviewAndItsKeyOutliveADayOfWaiting(t *testing.T) {
	start := utc.Now()
	now := start
	expires := start.Add(apitoken.RunTokenTTL)
	r := &model.Run{State: model.RunRunning, CommitReview: &model.CommitReview{}, TokenState: model.TokenIssued, TokenExpiresAt: &expires, Limit: &model.LimitWait{At: now, Until: now.Add(72 * time.Hour)}}
	k := newKeeps(t, func() time.Time { return now })
	k.fail = errors.New("the database is away")
	s := &Runs{cfg: RunConfig{Runs: waitingRun(t, r), Log: zap.NewNop()}, reviewHolds: k.holds, tokens: k.tokens}
	s.keepDuringLimit(t.Context(), r, now)
	require.Equal(t, 1, k.reviews)
	require.Zero(t, k.until)

	k.fail = nil
	for ; now.Before(start.Add(72 * time.Hour)); now = now.Add(10 * time.Minute) {
		s.keepDuringLimit(t.Context(), r, now)
		require.Greater(t, r.TokenExpiresAt.Sub(now), 22*time.Hour)
	}
	assert.Equal(t, start.Add(74*time.Hour), k.until)
	assert.Equal(t, 2, k.reviews, "written once")
	assert.Less(t, k.renewed, 80)

	ended := now
	r.Limit.EndedAt = &ended
	renewed := k.renewed
	s.keepDuringLimit(t.Context(), r, now.Add(23*time.Hour))
	assert.Equal(t, renewed, k.renewed, "a run that works has its day and no more")
}

// A review looks at the login of its reviewer, not at the other one.
func TestCommitReviews_TheLoginOfTheReviewer(t *testing.T) {
	ctx, rn, task := tenant.Set(t.Context(), "alice"), &model.Runner{ID: bson.NewObjectID()}, &taskmodel.Task{ProjectID: bson.NewObjectID()}
	store := newRunDesk(t)
	s := &CommitReviews{Runs: store.store, Now: utc.Now, Logins: &ClaudeLogins{Limits: store.store, Endpoints: endpoints(t, false), Now: utc.Now}}
	require.NoError(t, s.loginFree(ctx, task, rn, "claude-sonnet-5-6"))
	assert.Equal(t, model.Login{RunnerID: rn.ID}, store.asked)
	require.NoError(t, s.loginFree(ctx, task, rn, ""))
	assert.Equal(t, model.Login{RunnerID: rn.ID, Codex: true}, store.asked)
}
