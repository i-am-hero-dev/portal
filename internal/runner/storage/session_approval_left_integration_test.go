//go:build integration

package storage_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// The bound drops the oldest handoffs: the one of the request that just waited stays.
func TestSessionStore_TheNewestHandoffSurvivesOverflow(t *testing.T) {
	a := newApprovalList(t)
	left := func(i int) proto.SessionApproval {
		return proto.SessionApproval{Handle: fmt.Sprintf("h-%d", i), Request: fmt.Sprintf("req-%d", i), Tool: "Bash", Reason: "no", Since: utc.Now()}
	}
	for i := range model.MaxApprovalLog {
		a.sync(left(i))
	}
	a.sync(left(model.MaxApprovalLog))
	a.sync()

	got := a.stored().Approvals.Left
	require.Len(t, got, model.MaxApprovalLog)
	assert.Equal(t, model.RequestHash(fmt.Sprintf("req-%d", model.MaxApprovalLog)), got[len(got)-1])
	assert.NotContains(t, got, model.RequestHash("req-0"), "the oldest went")

	// One that is left again is the newest again, not there twice.
	a.sync(left(1))
	got = a.stored().Approvals.Left
	require.Len(t, got, model.MaxApprovalLog)
	assert.Equal(t, model.RequestHash("req-1"), got[len(got)-1])
	assert.Equal(t, 1, strings.Count(strings.Join(got, " "), model.RequestHash("req-1")))
}
