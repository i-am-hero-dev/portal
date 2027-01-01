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

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/tenant"
)

// The agent asks twice although its permissions are bypassed. It goes on by
// itself: no request is stored, no rule is used and no line is added.
func TestHostedAgentInDangerModeWaitsForNobody(t *testing.T) {
	t.Parallel()
	cmds, rn, r := commandFixture(t)
	r.SessionID = newUUID()
	runs := cmds.Runs.(*storage.RunStorage)
	require.NoError(t, runs.Set(t.Context(), rn.TenantID, r.ID, bson.D{{Key: "sessionID", Value: r.SessionID}, {Key: "danger", Value: true}}))
	store := cmds.Store.(*storage.SessionStore)
	approvals := service.SessionApprovals{Runs: runs, Store: store, Tasks: anyTask{}, Rules: fixedRules{"deny Bash(make *)"}}
	srv := approvalHub(t, nil, cmds, approvals, rn, r.ID.Hex(), r.LeaseEpoch)
	startAsking(t, srv.URL, r.SessionID, &proto.Run{ID: r.ID.Hex(), LeaseEpoch: r.LeaseEpoch, TaskKey: "DEMO-1", Title: "hello", Danger: true}, zap.NewNop())

	ctx := tenant.Set(context.Background(), rn.TenantID)
	var stored string
	eventually(t, func() bool {
		fresh, err := runs.Get(ctx, rn.TenantID, r.ID)
		require.NoError(t, err)
		require.Empty(t, fresh.PendingApprovals())
		require.Empty(t, fresh.ApprovalLog)
		page, err := store.SessionPage(ctx, fresh, service.SessionWindow, nil)
		require.NoError(t, err)
		raw, err := json.Marshal(page)
		require.NoError(t, err)
		stored = string(raw)
		return strings.Contains(stored, "continued after allow")
	}, 20*time.Second, 50*time.Millisecond)
	require.Contains(t, stored, "--permission-mode bypassPermissions")
	require.Contains(t, stored, "--disallowedTools AskUserQuestion")
}
