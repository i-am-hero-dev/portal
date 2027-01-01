package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/orchestrator"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/errx"
)

// runRig is a hand rig whose calls come from an orchestrator run of WORK, on a hub whose
// settings are read from the orchestrator mock.
func runRig(t *testing.T) (*handRig, *mocks.Orchestrators) {
	t.Helper()
	h := newHandRig(t)
	h.as = asToken(h.orchestratorToken())
	who := mocks.NewOrchestrators(t)
	who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(nil).Maybe() // below the limit
	return h, who
}

func (h *handRig) orchestratorToken() *apitokenmodel.Token {
	return &apitokenmodel.Token{
		RunID: "r1", RunRole: apitokenmodel.RoleOrchestrator, ProjectKey: "WORK", ProjectID: h.project.ID.Hex(),
		Scopes: []string{apitokenmodel.ScopeTasksRead, apitokenmodel.ScopeTasksWrite, apitokenmodel.ScopeReleasesWrite},
	}
}

// ownerKey is a key of the owner with the same scopes, which no run gate limits.
func ownerKey(scopes []string) func(context.Context) context.Context {
	return asToken(&apitokenmodel.Token{Name: "laptop", Scopes: scopes})
}

func (h *handRig) withOrchestrators(who *mocks.Orchestrators) {
	h.serve(func(s *mcpserver.Server) { s.WithOrchestrators(who) })
}

// A run of the orchestrator hands tasks only to the sessions that the settings list for
// tasks, whatever its model decides: nothing is recorded or sent for another one, and the
// refusal names the listed ones that are free. The owner's own key is not limited.
func TestMCP_AssignTask_TheOrchestratorUsesListedSessionsOnly(t *testing.T) {
	h, who := runRig(t)
	h.open = append(h.open, h.openSession("s-codex-2", "second"))
	listed := []string{"s-codex", "s-busy"}
	who.EXPECT().Silent(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().SilentOf(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().TaskSessions(mock.Anything, h.project.ID).RunAndReturn(func(context.Context, bson.ObjectID) ([]string, error) { return listed, nil }).Maybe()
	who.EXPECT().Back(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().BackAmong(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	h.withOrchestrators(who)
	to := func(session string) map[string]any {
		return map[string]any{"task_key": "WORK-1", "session_id": session, "text": "yours"}
	}

	who.EXPECT().FreeSessions(mock.Anything, h.project.ID, listed).Return([]orchestrator.Session{{ID: "s-codex", Name: "codex executor"}}, nil).Once()
	text := h.refused("assign_task", to("s-codex-2"))
	assert.Contains(t, text, "session s-codex-2 is not listed for tasks")
	assert.Contains(t, text, `Listed sessions that are free: s-codex "codex executor".`)

	who.EXPECT().FreeSessions(mock.Anything, h.project.ID, listed).Return(nil, nil).Once()
	assert.Contains(t, h.refused("assign_task", to("s-codex-2")), "No listed session is free now. Listed sessions: s-codex; s-busy.")

	listed = nil
	who.EXPECT().MayStartNewUnlisted(mock.Anything, mock.Anything).Return(errx.Conflict("the project has 3 open pull requests, the limit is 0; WORK-1 waits until the owner lists a session.")).Once()
	none := h.refused("assign_task", to("s-codex"))
	assert.Contains(t, none, "3 open pull requests, the limit is 0")
	assert.Contains(t, none, "until the owner lists a session")
	assert.Contains(t, none, "start_run takes only work that the limit does not hold")

	who.EXPECT().MayStartNewUnlisted(mock.Anything, mock.Anything).Return(nil).Once()
	assert.Contains(t, h.refused("assign_task", to("s-codex")), "does not hold this work: use start_run.")

	listed = []string{"s-codex"}
	h.assigns(func(in task.AssignInput) bool { return in.SessionID == "s-codex" })
	h.sends("s-codex", nil, "yours")
	h.must("assign_task", to("s-codex"))

	h.work.Assignment, listed = nil, nil
	h.as = ownerKey(h.orchestratorToken().Scopes)
	h.assigns(func(in task.AssignInput) bool { return in.SessionID == "s-codex-2" })
	h.sends("s-codex-2", nil, "yours")
	h.must("assign_task", to("s-codex-2"))
}

// listsNow reads a list of the settings as it is at the time of the call.
func listsNow(ids *[]string) func(context.Context, bson.ObjectID) ([]string, error) {
	return func(context.Context, bson.ObjectID) ([]string, error) { return *ids, nil }
}

// With no session listed a text to settle is not sent to start_run, which refuses it, and a
// back is, also one without a pull request, which the count would call a task to start.
func TestMCP_AssignTask_NoSessionListedAdvisesByTheWork(t *testing.T) {
	t.Run("a text to settle", func(t *testing.T) {
		g := newGateToolRig(t)
		who := mocks.NewOrchestrators(t)
		who.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return(nil, nil).Once()
		g.orchestrators = who
		g.as = asToken(&apitokenmodel.Token{
			RunID: "r1", RunRole: apitokenmodel.RoleOrchestrator, ProjectKey: g.project.Key, ProjectID: g.project.ID.Hex(),
			Scopes: []string{apitokenmodel.ScopeTasksRead, apitokenmodel.ScopeTasksWrite},
		})
		g.looks("s-codex", g.sentBack(), nil)
		g.start()

		text := g.refused("assign_task", g.assignArgs())
		assert.Contains(t, text, "only the step to settle it goes out, by assign_task to a listed session, not by start_run")
	})
	t.Run("a back", func(t *testing.T) {
		h := newHandRig(t) // MayStartNew is not expected: a back is not counted
		h.as = asToken(h.orchestratorToken())
		who := mocks.NewOrchestrators(t)
		who.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return(nil, nil).Once()
		who.EXPECT().BackAmong(mock.Anything, mock.Anything, mock.Anything).Return(&orchmodel.Back{State: orchmodel.AuthorGone}, nil).Once()
		h.withOrchestrators(who)

		assert.Contains(t, h.refused("assign_task", toSession("s-codex")), "does not hold a back: use start_run.")
	})
}
