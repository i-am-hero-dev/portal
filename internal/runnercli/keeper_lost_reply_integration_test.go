//go:build night

package runnercli

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/tenant"
)

// Every reply that confirms a rule's decision is lost on the way. The agent
// still gets exactly the recorded decisions, and no request is left open.
func TestHostedAgentGetsTheRecordedDecisionAfterALostReply(t *testing.T) {
	t.Parallel()
	cmds, rn, r := commandFixture(t)
	r.SessionID = newUUID()
	runs := cmds.Runs.(*storage.RunStorage)
	require.NoError(t, runs.Set(t.Context(), rn.TenantID, r.ID, bson.D{{Key: "sessionID", Value: r.SessionID}}))
	store := cmds.Store.(*storage.SessionStore)
	approvals := service.SessionApprovals{Runs: runs, Store: store, Tasks: anyTask{}, Rules: fixedRules{"allow Bash(git *)", "deny Bash(make *)"}}
	var lost atomic.Int32
	srv := approvalHub(t, func(q *proto.ApprovalExchange) bool {
		if q.Op != proto.ApprovalSettle {
			return false
		}
		lost.Add(1)
		return true
	}, cmds, approvals, rn, r.ID.Hex(), r.LeaseEpoch)
	startAsking(t, srv.URL, r.SessionID, &proto.Run{ID: r.ID.Hex(), LeaseEpoch: r.LeaseEpoch, TaskKey: "DEMO-1", Title: "hello"}, zap.NewNop())

	ctx := tenant.Set(context.Background(), rn.TenantID)
	var last *model.Run
	eventually(t, func() bool {
		var err error
		last, err = runs.Get(ctx, rn.TenantID, r.ID)
		require.NoError(t, err)
		for _, p := range last.PendingApprovals() {
			require.NotEmpty(t, p.Decision, "never open for a second decision")
		}
		page, err := store.SessionPage(ctx, last, service.SessionWindow, nil)
		require.NoError(t, err)
		raw, err := json.Marshal(page)
		require.NoError(t, err)
		return strings.Contains(string(raw), "continued after deny")
	}, 20*time.Second, 20*time.Millisecond)
	require.EqualValues(t, 2, lost.Load())
	require.Len(t, last.ApprovalLog, 2)
	require.Equal(t, []string{model.Allow, model.Deny}, []string{last.ApprovalLog[0].Decision, last.ApprovalLog[1].Decision})
}
