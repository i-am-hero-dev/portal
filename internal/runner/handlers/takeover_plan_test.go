package handlers_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

// One take-over of a counted session is free. Opening it again, by a Resume or
// by another take-over, needs a run of the day.
func TestTakeOver_OnlyTheFirstOneIsFree(t *testing.T) {
	h := openedByHand(t)
	h.e.choose(t, h.first)
	lastService.SetEntitlements(usedUp(t))
	for _, path := range []string{h.take.ID + "/resume", h.agentRun + "/takeover"} {
		_, answer := h.e.do(t, pageReq(h.base+"/"+path, nil, "alice"))
		require.Contains(t, answer, "allows 20 agent runs a day", path)
		require.Zero(t, runsOpened(model.RunQueued), path)
	}
	lastService.SetEntitlements(nil)
	_, _ = h.e.do(t, pageReq(h.base+"/"+h.agentRun+"/takeover", nil, "alice"))
	require.Equal(t, 1, runsOpened(model.RunQueued), "with runs left it opens")
}
