//go:build integration

package storage_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// Who decided stays with the pending request when later decisions push its line out of the log,
// also when the runner reports the list anew.
func TestApprovals_TheExplanationOutlivesTheLog(t *testing.T) {
	a := newApprovalList(t)
	asks := []proto.SessionApproval{{Handle: "h-a", Request: "1", Tool: "Bash"}, {Handle: "h-b", Request: "2", Tool: "Bash"}}
	a.sync(asks...)
	timeout := record("h-a", model.Deny)
	timeout.Via = model.RefusedUnanswered
	for _, rec := range []*model.ApprovalRecord{timeout, record("h-b", model.Deny)} {
		won, err := a.sessions.Answer(a.ctx, a.run, rec)
		require.NoError(t, err)
		require.True(t, won)
	}
	for i := range model.MaxApprovalLog {
		won, err := a.sessions.Settle(a.ctx, a.run, record(fmt.Sprintf("h-%d", i), model.Allow))
		require.NoError(t, err)
		require.True(t, won)
	}
	require.Nil(t, a.stored().SettledApproval("h-a"), "its line is gone")
	for range 2 {
		got := a.sync(asks...)
		require.Equal(t, []string{model.RefusedUnanswered, model.ApprovedOnWeb}, []string{got[0].Via, got[1].Via})
	}
}
