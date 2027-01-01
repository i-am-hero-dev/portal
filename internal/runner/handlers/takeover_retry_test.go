package handlers_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A take-over that opened nothing leaves the free one for the next try.
func TestTakeOver_ATryThatOpenedNothingIsNotCounted(t *testing.T) {
	p := newTakeOverPage(t, "ok")
	lastService.SetEntitlements(usedUp(t))
	p.press(t)
	p.report("4", model.RunExited, "")
	p.report("4", model.RunCleaned, "/data/runs/x")
	_, take := p.lease(t, p.tok)
	// The runner tells the session id while it still prepares.
	code, _ := p.env.report(t, p.tok, take.ID, model.RunPreparing)
	require.Equal(t, http.StatusOK, code)
	code, body := p.do(t, jsonReq(fmt.Sprintf(proto.PathReportFmt, take.ID), `{"state":"cleaned","error":"could not start: herdr is closed"}`, p.tok))
	require.Equal(t, http.StatusOK, code, body)
	p.press(t)
	queued := lastMem.which(func(r *model.Run) bool { return r.TakeOver && r.State == model.RunQueued })
	require.Len(t, queued, 1)
}
