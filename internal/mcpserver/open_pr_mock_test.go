package mcpserver_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskpr"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/utc"
)

// Only the session that holds the task opens its pull request, and the hand-over is stored
// only when the pull request lets it through.
func TestMCP_OpenPR(t *testing.T) {
	r := newRig(t)
	pulls := mocks.NewPullRequests(t)
	r.serve(func(s *mcpserver.Server) { s.WithPullRequests(pulls) })
	args := map[string]any{"task_key": "WORK-1", "repo": "acme/app"}
	claim := func(actorID string, left time.Duration) {
		r.work.Claim = &taskmodel.Claim{ActorID: actorID, ExpiresAt: utc.Now().Add(left)}
	}

	r.refused("open_pr", args)
	claim("tok-other", time.Hour)
	assert.Contains(t, r.refused("open_pr", args), "you do not hold")
	claim(r.caller.ID, -time.Minute)
	assert.Contains(t, r.refused("open_pr", args), "you do not hold", "a claim that ended")

	claim(r.caller.ID, time.Hour)
	held := mock.MatchedBy(func(s *taskmodel.Task) bool { return s.ID == r.work.ID })
	pulls.EXPECT().Open(mock.Anything, held, "acme/app").Return(taskpr.Opened{Number: 7, URL: "https://github.com/acme/app/pull/7", Existed: true}, nil).Once()
	out := r.must("open_pr", args)
	assert.Contains(t, out, `"number":7`)
	assert.Contains(t, out, `"existed":true`)
	pulls.EXPECT().Open(mock.Anything, held, "acme/other").Return(taskpr.Opened{}, errors.New("not a confirmed repo")).Once()
	assert.Contains(t, r.refused("open_pr", map[string]any{"task_key": "WORK-1", "repo": "acme/other"}), "not a confirmed repo")

	r.as = limitedToWork
	r.tasks.Service.EXPECT().GetByKey(mock.MatchedBy(func(ctx context.Context) bool { return areascope.From(ctx) != nil }), "DEMO-1").Return(nil, task.ErrTaskNotFound).Once()
	assert.Contains(t, r.refused("open_pr", map[string]any{"task_key": "DEMO-1", "repo": "acme/app"}), "not found")
	r.as = nil

	r.noBack()
	pulls.EXPECT().CheckHandOver(mock.Anything, held, mock.MatchedBy(func(rep *taskmodel.Report) bool { return rep.Summary == "built" })).
		Return(errors.New("push the branch, call open_pr")).Once()
	report := map[string]any{"task_key": "WORK-1", "state": "ready_for_review", "summary": "built", "no_code": true}
	assert.Contains(t, r.refused("report_progress", report), "call open_pr")
}
