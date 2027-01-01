package mcpserver_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/orchestrator"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// backRig is a run rig with WORK-1 sent back; s-busy wrote the commit and s-free is another
// listed session. waits are the sessions at a usage limit.
type backRig struct {
	*handRig
	who     *mocks.Orchestrators
	starter *mocks.ExecutorStarter
	waits   []mcpserver.LimitWaitView
}

// limitsMock keeps the embedded field from hiding the method of the same name.
type limitsMock = mocks.LimitWaits

type runsWithLimits struct {
	*mocks.Runs
	*mocks.ExecutorStarter
	*mocks.RunStarter
	*limitsMock
}

func newBackRig(t *testing.T) *backRig {
	t.Helper()
	h, who := runRig(t)
	h.work.Status = taskmodel.StatusInProgress
	h.open = append(h.open, h.openSession("s-busy", ""), h.openSession("s-free", ""))
	limits := mocks.NewLimitWaits(t)
	b := &backRig{handRig: h, who: who, starter: mocks.NewExecutorStarter(t)}
	limits.EXPECT().LimitWaits(mock.Anything).RunAndReturn(listsWaits(&b.waits)).Maybe()
	h.cfg.Runs = runsWithLimits{mocks.NewRuns(t), b.starter, mocks.NewRunStarter(t), limits}
	who.EXPECT().Silent(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().SilentOf(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return([]string{"s-busy", "s-free"}, nil).Maybe()
	h.withOrchestrators(who)
	return b
}

func (b *backRig) sentBack(back *orchmodel.Back) {
	b.who.EXPECT().Back(mock.Anything, mock.Anything).Return(back, nil)
}

func (b *backRig) canTake(session string, can bool) {
	b.who.EXPECT().CanTake(mock.Anything, mock.Anything, session).Return(can, nil).Once()
}

// handedTo expects the hand-over to the session, stored and sent.
func (b *backRig) handedTo(session string, text ...string) {
	b.assigns(func(in task.AssignInput) bool { return in.SessionID == session })
	b.sends(session, nil, text...)
}

func toSession(session string) map[string]any {
	return map[string]any{"task_key": "WORK-1", "session_id": session, "text": "yours", "ttl_minutes": 240}
}

// A run does not move a back away from its free author. It does when the author is busy,
// gone, unknown, gave it up or waits for a usage limit; other callers are not limited.
func TestMCP_AssignTask_WhenABackLeavesItsAuthor(t *testing.T) {
	for name, tc := range map[string]struct {
		back  orchmodel.Back
		limit bool
		owner bool
		moves bool
	}{
		"busy":                 {back: orchmodel.Back{SessionID: "s-busy", State: orchmodel.AuthorBusy}, moves: true},
		"free":                 {back: orchmodel.Back{SessionID: "s-busy", State: orchmodel.AuthorFree}},
		"gone":                 {back: orchmodel.Back{SessionID: "s-busy", State: orchmodel.AuthorGone}, moves: true},
		"nobody knows":         {back: orchmodel.Back{State: orchmodel.AuthorGone}, moves: true},
		"free but gave it up":  {back: orchmodel.Back{SessionID: "s-busy", State: orchmodel.AuthorFree, Declined: true}, moves: true},
		"free but at a limit":  {back: orchmodel.Back{SessionID: "s-busy", State: orchmodel.AuthorFree}, limit: true, moves: true},
		"the caller is no run": {back: orchmodel.Back{SessionID: "s-busy", State: orchmodel.AuthorFree}, owner: true, moves: true},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBackRig(t)
			b.sentBack(&tc.back)
			if tc.limit {
				b.waits = []mcpserver.LimitWaitView{{TaskKey: "WORK-1", SessionID: "s-busy", State: "waiting for the limit reset at 21:30 UTC"}}
			}
			if tc.owner {
				b.as = ownerKey(b.orchestratorToken().Scopes)
			}
			if !tc.moves {
				assert.Contains(t, b.refused("assign_task", toSession("s-free")), "session s-busy, which wrote the commit, is free. Assign it there.")
				return
			}
			if !tc.owner {
				b.canTake("s-free", true)
				b.canTake("s-free", true)
			}
			b.handedTo("s-free")
			b.must("assign_task", toSession("s-free"))
		})
	}
}

// A back is queued on nobody, also not on its author: it waits until a session is free.
func TestMCP_AssignTask_ABackIsNotQueued(t *testing.T) {
	for name, back := range map[string]orchmodel.Back{
		"busy author": {SessionID: "s-busy", State: orchmodel.AuthorBusy},
		"no author":   {State: orchmodel.AuthorGone},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBackRig(t)
			b.sentBack(&back)
			b.canTake("s-busy", false)
			assert.Contains(t, b.refused("assign_task", toSession("s-busy")), "session s-busy is not free. A back does not wait behind other work")
		})
	}
}

// The session takes other work between the check and the message: the assignment is taken
// back and nothing is sent.
func TestMCP_AssignTask_ABackWhoseSessionGotWorkMeanwhile(t *testing.T) {
	b := newBackRig(t)
	b.sentBack(&orchmodel.Back{SessionID: "s-busy", State: orchmodel.AuthorBusy})
	b.canTake("s-free", true)
	b.canTake("s-free", false)
	a := b.assigns(func(task.AssignInput) bool { return true })
	b.givesUp(a, true)
	b.hands.EXPECT().CancelAssignment(mock.Anything, b.work.ID.Hex(), a).Return(nil).Once()
	assert.Contains(t, b.refused("assign_task", toSession("s-free")), "session s-free is not free")
}

// Another session is told whose hand-over to read before the code; the author is not told
// about its own work.
func TestMCP_AssignTask_ABackSaysWhatToRead(t *testing.T) {
	sha := handSHA
	for session, told := range map[string]bool{"s-free": true, "s-busy": false} {
		t.Run(session, func(t *testing.T) {
			b := newBackRig(t)
			b.comments.CommentService.ExpectedCalls = nil
			b.comments.CommentService.EXPECT().ListByTask(mock.Anything, b.work.ID.Hex()).Return([]*taskmodel.Comment{
				{ID: bson.NewObjectID(), CreatedAt: utc.Now().Add(-time.Hour), Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, Commits: []taskmodel.CommitRef{{SHA: sha[:9]}}}},
				{ID: bson.NewObjectID(), CreatedAt: utc.Now(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: sha}},
			}, nil)
			b.sentBack(&orchmodel.Back{SessionID: "s-busy", State: orchmodel.AuthorBusy})
			b.canTake(session, true)
			b.canTake(session, true)
			var sent string
			b.assigns(func(task.AssignInput) bool { return true })
			b.queue.EXPECT().SendAs(mock.Anything, mock.Anything, session, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID, sid, _, text string) (*agentmsg.Message, error) {
				sent = text
				return &agentmsg.Message{ID: id, SessionID: sid}, nil
			}).Once()
			b.must("assign_task", toSession(session))
			if told {
				assert.Contains(t, sent, "back on "+sha[:8])
			}
			assert.Equal(t, told, strings.Contains(sent, "Before the code read its hand-over of"))
		})
	}
}

// A run takes back only what the orchestrator lets it: not a task that its session has seen,
// and not the back of a free author, unless that one waits for a usage limit.
func TestMCP_UnassignTask_ByARun(t *testing.T) {
	b := newBackRig(t)
	b.work.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s-busy", ExpiresAt: utc.Now().Add(time.Hour)}
	args := map[string]any{"task_key": "WORK-1", "session_id": "s-busy"}
	may := func(err error) { b.who.EXPECT().MayWithdraw(mock.Anything, mock.Anything).Return(err).Once() }
	withdraws := func() {
		b.hands.EXPECT().Withdraw(mock.Anything, mock.MatchedBy(func(k *taskmodel.Task) bool { return k.ID == b.work.ID }), "s-busy").Return(nil).Once()
	}

	may(orchestrator.ErrSeen)
	assert.Contains(t, b.refused("unassign_task", args), "has seen this assignment")
	may(orchestrator.ErrAuthorWaits)
	assert.Contains(t, b.refused("unassign_task", args), "waits for the session that wrote the commit")

	b.waits = []mcpserver.LimitWaitView{{TaskKey: "WORK-1", SessionID: "s-busy", State: "waiting for the limit reset at 21:30 UTC"}}
	may(orchestrator.ErrAuthorWaits)
	withdraws()
	b.must("unassign_task", args)

	b.waits = nil
	may(nil)
	withdraws()
	b.must("unassign_task", args)
}

// A new run is another session too: none is started while the author can take its back.
func TestMCP_StartRun_ABackStartsNoRunWhileItsAuthorCanTakeIt(t *testing.T) {
	b := newBackRig(t)
	b.sentBack(&orchmodel.Back{SessionID: "s-busy", State: orchmodel.AuthorFree})
	assert.Contains(t, b.refused("start_run", map[string]any{"task_key": "WORK-1"}), "session s-busy, which wrote the commit")
}

func listsWaits(waits *[]mcpserver.LimitWaitView) func(context.Context) ([]mcpserver.LimitWaitView, error) {
	return func(context.Context) ([]mcpserver.LimitWaitView, error) { return *waits, nil }
}
