//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/utc"
)

type approvalList struct {
	t        *testing.T
	ctx      context.Context
	run      *model.Run
	runs     *storage.RunStorage
	sessions *storage.SessionStore
}

func newApprovalList(t *testing.T) *approvalList {
	t.Helper()
	ctx, runs, sessions, r := hostedRun(t)
	return &approvalList{t: t, ctx: ctx, run: r, runs: runs, sessions: sessions}
}

func (a *approvalList) sync(pending ...proto.SessionApproval) []proto.SessionApproval {
	a.t.Helper()
	reply, err := a.sessions.Exchange(a.ctx, a.run, &proto.ApprovalExchange{Op: proto.ApprovalSync, Session: movedSession, Pending: pending})
	require.NoError(a.t, err)
	return reply.Pending
}

func (a *approvalList) stored() *model.Run {
	a.t.Helper()
	r, err := a.runs.Get(a.ctx, "alice", a.run.ID)
	require.NoError(a.t, err)
	return r
}

func record(handle, decision string) *model.ApprovalRecord {
	return &model.ApprovalRecord{
		Handle: handle, Tool: "Bash", Decision: decision, Via: model.ApprovedOnWeb, ActorID: "alice",
		Rule: "a rule", IP: "192.0.2.1", Device: "Safari on iOS", At: utc.Now().Truncate(time.Millisecond),
	}
}

// A request keeps its date, takes exactly one decision, and the decision stays
// with it also when the runner reports the list anew.
func TestSessionStore_OneDecisionForARequest(t *testing.T) {
	a := newApprovalList(t)
	since := utc.Now().Add(-time.Minute).Truncate(time.Millisecond)
	ask := proto.SessionApproval{Handle: "h-1", Request: "$request", Tool: "Bash", Reason: "$reason", Since: since}
	got := a.sync(ask)
	require.Len(t, got, 1)
	got[0].Since = got[0].Since.UTC()
	require.Equal(t, ask, got[0], "every field of a request")
	again := ask
	again.Since = utc.Now()
	require.Equal(t, since.UTC(), a.sync(again)[0].Since.UTC(), "asking again does not start the time anew")

	results := make(chan bool, 2)
	records := []*model.ApprovalRecord{record("h-1", proto.Allow), record("h-1", proto.Deny)}
	for _, rec := range records {
		go func() {
			won, err := a.sessions.Answer(a.ctx, a.run, rec)
			results <- err == nil && won
		}()
	}
	require.ElementsMatch(t, []bool{true, false}, []bool{<-results, <-results})
	log := a.stored().ApprovalLog
	require.Len(t, log, 1)
	want := *records[0]
	if log[0].Decision == proto.Deny {
		want = *records[1]
	}
	log[0].At = log[0].At.UTC()
	want.At = want.At.UTC()
	require.Equal(t, want, log[0], "every field of a decision")

	require.Equal(t, log[0].Decision, a.sync(ask)[0].Decision)
	require.Empty(t, a.sync(), "the runner passed it on")
	require.Equal(t, log[0].Decision, a.sync(ask)[0].Decision, "the log keeps what the list lost")
	won, err := a.sessions.Answer(a.ctx, a.run, record("h-1", proto.Allow))
	require.NoError(t, err)
	require.False(t, won)

	a.sync(proto.SessionApproval{Handle: "h-2", Request: "req-2", Tool: "Bash"})
	won, err = a.sessions.Settle(a.ctx, a.run, record("h-2", proto.Allow))
	require.NoError(t, err)
	require.False(t, won, "a request that a person sees stays with the person")
	a.sync()
	won, err = a.sessions.Answer(a.ctx, a.run, record("h-2", proto.Allow))
	require.NoError(t, err)
	require.False(t, won, "it is not pending any more")
	for i, want := range []bool{true, false} {
		won, err = a.sessions.Settle(a.ctx, a.run, record("h-3", proto.Allow))
		require.NoError(t, err)
		require.Equal(t, want, won, "settled %d", i)
	}
}

// Nothing is exchanged or answered for an old lease or a run that is over.
func TestSessionStore_ApprovalsOfTheLeaseOnly(t *testing.T) {
	a := newApprovalList(t)
	ask := proto.SessionApproval{Handle: "h-1", Request: "req-1", Tool: "Bash"}
	a.sync(ask)
	require.NoError(t, a.runs.Set(a.ctx, "alice", a.run.ID, bson.D{{Key: "leaseEpoch", Value: 2}}))
	fresh, ctx := a.stored(), proto.WithLeaseEpoch(a.ctx, 2)
	won, err := a.sessions.Answer(ctx, fresh, record("h-1", proto.Allow))
	require.NoError(t, err)
	require.False(t, won, "the request belongs to the old lease")
	_, err = a.sessions.Exchange(a.ctx, a.run, &proto.ApprovalExchange{Op: proto.ApprovalList, Session: movedSession})
	require.ErrorIs(t, err, runner.ErrRunNotFound)
	require.NoError(t, a.runs.Set(a.ctx, "alice", a.run.ID, bson.D{{Key: "state", Value: model.RunExited}}))
	_, err = a.sessions.Exchange(ctx, fresh, &proto.ApprovalExchange{Op: proto.ApprovalList, Session: movedSession})
	require.ErrorIs(t, err, runner.ErrRunNotFound)
}

// A run whose agent is lost or being stopped grants nothing more.
func TestSessionStore_NoApprovalAfterTheAgent(t *testing.T) {
	for name, set := range map[string]bson.E{
		"agent lost":      {Key: "keeperIssue", Value: model.KeeperLost},
		"stopping":        {Key: "cancelRequested", Value: true},
		"task closed":     {Key: "taskStop", Value: true},
		"another session": {Key: "sessionID", Value: "another-session"},
		"no keeper":       {Key: "keeperSession", Value: false},
	} {
		a := newApprovalList(t)
		a.sync(proto.SessionApproval{Handle: "h-1", Request: "req-1", Tool: "Bash"})
		require.NoError(t, a.runs.Set(a.ctx, "alice", a.run.ID, bson.D{set}))
		won, err := a.sessions.Answer(a.ctx, a.run, record("h-1", proto.Allow))
		require.NoError(t, err)
		require.False(t, won, name)
		won, err = a.sessions.Settle(a.ctx, a.run, record("h-2", proto.Allow))
		require.NoError(t, err)
		require.False(t, won, name)
		_, err = a.sessions.Exchange(a.ctx, a.run, &proto.ApprovalExchange{Op: proto.ApprovalList, Session: movedSession})
		require.ErrorIs(t, err, runner.ErrRunNotFound, name)
		require.Empty(t, a.stored().ApprovalLog, name)
	}
}

// A judge of a terminal session records also while its dialog is open, not
// while the run is stopping.
func TestSessionStore_JudgedInATerminal(t *testing.T) {
	a := newApprovalList(t)
	require.NoError(t, a.runs.Set(a.ctx, "alice", a.run.ID, bson.D{{Key: "mode", Value: model.ModeHandsOn}, {Key: "keeperSession", Value: false}, {Key: "state", Value: model.RunWaiting}}))
	r := a.stored()
	won, err := a.sessions.Judged(a.ctx, r, record("h-1", model.AskOwner))
	require.NoError(t, err)
	require.True(t, won)
	require.NoError(t, a.runs.Set(a.ctx, "alice", a.run.ID, bson.D{{Key: "cancelRequested", Value: true}}))
	won, err = a.sessions.Judged(a.ctx, r, record("h-2", proto.Allow))
	require.NoError(t, err)
	require.False(t, won)
}

// The runner empties the list when a turn is cancelled: what the judge left stays, hashed.
func TestSessionStore_KeepsWhatTheJudgeLeft(t *testing.T) {
	a := newApprovalList(t)
	a.sync(proto.SessionApproval{Handle: "h-1", Request: "$left", Tool: "Bash", Reason: "secret-token", Since: utc.Now()},
		proto.SessionApproval{Handle: "h-2", Request: "plain", Tool: "Bash", Since: utc.Now()})
	a.sync()
	require.Equal(t, []string{model.RequestHash("$left")}, a.stored().Approvals.Left)
}
