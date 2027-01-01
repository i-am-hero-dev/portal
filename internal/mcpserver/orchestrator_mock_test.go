package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// releaseRig is a run rig with a release service.
func releaseRig(t *testing.T) (*handRig, *mocks.Releases) {
	t.Helper()
	h, _ := runRig(t)
	releases := mocks.NewReleases(t)
	h.serve(func(s *mcpserver.Server) { s.WithReleases(releases) })
	return h, releases
}

func aMark(kind string) *releasemodel.Mark {
	return &releasemodel.Mark{ID: bson.NewObjectID(), Kind: kind, ByID: "x"}
}

// An orchestrator run ends and approves only as an agent does, so that the release service
// keeps what a person set or withdrew; the owner's own token is not limited.
func TestMCP_Orchestrator_LeavesThePersonsMarks(t *testing.T) {
	h, releases := releaseRig(t)
	clear := map[string]any{"project_key": "WORK", "mark_id": "m1"}
	approve := map[string]any{"project_key": "WORK", "sha": "a1b2c3d4", "reason": "read"}

	releases.EXPECT().ClearOfAgent(mock.Anything, h.project.ID, "m1").Return(nil, release.ErrPersonsMark).Once()
	assert.Contains(t, h.refused("clear_mark", clear), "Release card")
	releases.EXPECT().ClearOfAgent(mock.Anything, h.project.ID, "m1").Return(aMark(releasemodel.KindHold), nil).Once()
	h.must("clear_mark", clear)
	releases.EXPECT().ApproveOfAgent(mock.Anything, h.project.ID, "a1b2c3d4", "read").Return(nil, release.ErrPersonSaidNo).Once()
	assert.Contains(t, h.refused("approve_commit", approve), "An ok review of the commit lets it ship")

	h.as = ownerKey(h.orchestratorToken().Scopes)
	releases.EXPECT().Clear(mock.Anything, h.project.ID, "m1").Return(aMark(releasemodel.KindApproval), nil).Once()
	h.must("clear_mark", clear)
	releases.EXPECT().Approve(mock.Anything, h.project.ID, "a1b2c3d4", "read").Return(aMark(releasemodel.KindApproval), nil).Once()
	h.must("approve_commit", approve)
}

// The session of a run is in no list, so naming it must not cost the hand-out: what it names
// is dropped. Another caller's sender is passed on, and its refusal leaves nothing recorded.
func TestMCP_Orchestrator_NamesItsOwnSession(t *testing.T) {
	h, who := runRig(t)
	who.EXPECT().Silent(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().SilentOf(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().TaskSessions(mock.Anything, h.project.ID).Return([]string{"s-codex"}, nil).Maybe()
	who.EXPECT().ReviewSessions(mock.Anything, h.project.ID).Return(nil, nil).Maybe()
	who.EXPECT().Back(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	h.withOrchestrators(who)
	args := map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "from_session_id": "s-of-the-run", "text": "yours"}
	sends := func(from string, err error) {
		h.queue.EXPECT().SendAs(mock.Anything, mock.Anything, "s-codex", from, mock.Anything).Return(&agentmsg.Message{ID: bson.NewObjectID(), SessionID: "s-codex"}, err).Once()
	}

	sends("", nil)
	h.assigns(func(task.AssignInput) bool { return true })
	h.must("assign_task", args)
	sends("", nil)
	h.must("send_session_message", args)

	h.as, h.work.Assignment = ownerKey(h.orchestratorToken().Scopes), nil
	unknown := errx.NotFound("from_session_id: unknown")
	sends("s-of-the-run", unknown)
	a := h.assigns(func(task.AssignInput) bool { return true })
	h.queue.EXPECT().Recall(mock.Anything, mock.MatchedBy(func(id bson.ObjectID) bool { return id.Hex() == a.MessageID })).Return(false, nil).Once()
	h.givesUp(a, true)
	h.hands.EXPECT().CancelAssignment(mock.Anything, h.work.ID.Hex(), a).Return(nil).Once()
	assert.Contains(t, h.refused("assign_task", args), "from_session_id")
	sends("s-of-the-run", unknown)
	assert.Contains(t, h.refused("send_session_message", args), "from_session_id")
}

// The gate of a run stands before every tool of the server: a task of another project and a
// tool that is not on the list are refused. Which tools and inputs pass is the gate's table.
func TestMCP_Orchestrator_TheGateStandsBeforeTheTools(t *testing.T) {
	h, _ := runRig(t)
	other := h.newTask("DEMO-1", "elsewhere")
	other.ProjectID = bson.NewObjectID()
	h.has(other)
	h.projects.EXPECT().GetByID(mock.Anything, other.ProjectID.Hex()).Return(nil, release.ErrNoMark).Maybe()
	h.serve()
	assert.Contains(t, h.refused("get_task", map[string]any{"task_key": "DEMO-1"}), "belongs to one agent run")
	assert.Contains(t, h.refused("claim_task", map[string]any{"task_key": "WORK-1"}), "may not call claim_task")
	h.must("get_task", map[string]any{"task_key": "WORK-1"})
}

// update_task of a run closes a task by the closing rule only, and leaves its parent open:
// nobody checked the rule for that one.
func TestMCP_Orchestrator_ClosesByTheRuleOnly(t *testing.T) {
	h, releases := releaseRig(t)
	h.work.Status = taskmodel.StatusReview
	closeIt := map[string]any{"task_key": "WORK-1", "status": taskmodel.StatusDone}
	releases.EXPECT().MayClose(mock.Anything, mock.Anything).Return(errx.Conflict("nobody reviewed it")).Once()
	assert.Contains(t, h.refused("update_task", closeIt), "nobody reviewed it")

	releases.EXPECT().MayClose(mock.Anything, mock.MatchedBy(func(k *taskmodel.Task) bool { return k.ID == h.work.ID })).Return(nil).Once()
	h.updates(h.work, func(in *task.UpdateInput) bool { return in.LeaveParent && *in.Status == taskmodel.StatusDone },
		func() { h.work.Status = taskmodel.StatusDone })
	assert.Contains(t, h.must("update_task", closeIt), `"status":"done"`)
}
