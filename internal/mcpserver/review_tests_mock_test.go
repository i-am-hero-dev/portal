package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/testtrain"
)

// No review starts while the tests of the commit are not over; get_task says so.
func TestStartReview_AfterTheTests(t *testing.T) {
	v := newRVRig(t)
	all := []testtrain.Standing{{Repo: "acme/app", SHA: rvSHA, Kind: "browser"}}
	tests := mocks.NewTests(t)
	tests.EXPECT().OfTask(mock.Anything, v.work.ID).Return(all, nil)
	tests.EXPECT().Unplanned(mock.Anything, mock.Anything).Return(false, nil).Maybe()
	v.cfg.Tests = tests
	v.delivery(rvHead(v, rvSHA), delivery.Belongs{Own: true})
	v.serve()
	assert.Contains(t, v.refused("start_review", rvStartArgs("Codex", "")), "not over yet (browser)")
	assert.Contains(t, v.must("get_task", map[string]any{"task_key": "WORK-1"}), `"testing":true`)

	all[0].Job = &testtrain.Job{State: testtrain.Passed}
	v.starts()
	v.must("start_review", rvStartArgs("Codex", ""))
}
