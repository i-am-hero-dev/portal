//go:build night

package runnercli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// The runner updates itself while a hosted session waits for a person. It does
// not wait for the answer, which may take days. The agent lives on in its own
// keeper process, and the new runner passes on the answer to the same request.
func TestSelfUpdate_KeepsASessionWaitingForAnApproval(t *testing.T) {
	update := newUpdEnv(t)
	cmds, rn, r := commandFixture(t)
	r.SessionID = newUUID()
	require.NoError(t, cmds.Runs.(*storage.RunStorage).Set(t.Context(), rn.TenantID, r.ID, bson.D{{Key: "sessionID", Value: r.SessionID}}))
	store := cmds.Store.(*storage.SessionStore)
	approvals := service.SessionApprovals{Runs: cmds.Runs, Store: store, Tasks: anyTask{}, Rules: fixedRules{"allow Bash(git status*)"}}
	srv := approvalHub(t, nil, cmds, approvals, rn, r.ID.Hex(), r.LeaseEpoch)
	runs := startAsking(t, srv.URL, r.SessionID, &proto.Run{ID: r.ID.Hex(), LeaseEpoch: r.LeaseEpoch, TaskKey: "DEMO-1", Title: "hello"}, zap.NewNop())
	get := func() *model.Run {
		fresh, err := cmds.Runs.Get(context.Background(), rn.TenantID, r.ID)
		require.NoError(t, err)
		return fresh
	}
	events := func() string {
		page, err := store.SessionPage(tenant.Set(context.Background(), rn.TenantID), get(), service.SessionWindow, nil)
		require.NoError(t, err)
		raw, err := json.Marshal(page)
		require.NoError(t, err)
		return string(raw)
	}
	eventually(t, func() bool { return len(get().PendingApprovals()) == 1 }, 20*time.Second, 50*time.Millisecond)
	asked := get().PendingApprovals()[0]
	starts := strings.Count(events(), "started with")
	require.Positive(t, starts)

	require.NoError(t, update.s.apply(t.Context(), &update.upd))
	require.EqualValues(t, 1, runs.pool.active.Load(), "the session is live")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	old := &Loop{Hub: NewClient(srv.URL, "paired"), Cfg: runs.cfg, Log: zap.NewNop(), keepers: runs.pool}
	require.ErrorIs(t, old.Leases(ctx), ErrRestart, "the update does not wait for a person")
	runs.restart()

	after := get()
	require.Empty(t, after.KeeperIssue)
	require.Equal(t, []model.SessionApproval{asked}, after.PendingApprovals(), "the same request still waits")
	person := actor.WithPerson(tenant.Set(t.Context(), rn.TenantID), "alice")
	require.NoError(t, approvals.AnswerOnWeb(person, service.WebAnswer{Run: r.ID.Hex(), Handle: asked.Handle, Decision: model.Allow, Epoch: r.LeaseEpoch}))
	eventually(t, func() bool { return strings.Contains(events(), "continued after allow") }, 20*time.Second, 50*time.Millisecond)
	require.Equal(t, starts, strings.Count(events(), "started with"), "the same agent, not a new one")
	require.Empty(t, get().KeeperIssue)
}
