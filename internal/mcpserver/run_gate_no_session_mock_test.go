package mcpserver_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/errx"
)

func TestMCP_AssignTask_NoSessionListedKeepsTheTextRefusal(t *testing.T) {
	g := newGateToolRig(t)
	who := mocks.NewOrchestrators(t) // MayStartNewUnlisted is not expected
	who.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return(nil, nil).Once()
	g.orchestrators = who
	g.as = asToken(&apitokenmodel.Token{
		RunID: "r1", RunRole: apitokenmodel.RoleOrchestrator, ProjectKey: g.project.Key, ProjectID: g.project.ID.Hex(),
		Scopes: []string{apitokenmodel.ScopeTasksRead, apitokenmodel.ScopeTasksWrite},
	})
	g.looks("s-codex", taskread.Pass{}, errx.Conflict("its text waits for the answer to its open question"))
	g.start()

	text := g.refused("assign_task", g.assignArgs())
	assert.Contains(t, text, "start_run refuses it too: ")
	assert.Contains(t, text, "waits for the answer to its open question")
	assert.NotContains(t, text, "use start_run")
}

func TestMCP_AssignTask_NoSessionListedAndTheBackCannotBeRead(t *testing.T) {
	h := newHandRig(t)
	h.as = asToken(h.orchestratorToken())
	who := mocks.NewOrchestrators(t)
	who.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return(nil, nil).Once()
	who.EXPECT().BackAmong(mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("no primary")).Once()
	h.withOrchestrators(who)

	text := h.refused("assign_task", toSession("s-codex"))
	assert.Contains(t, text, "could not be read")
	assert.Contains(t, text, "try again")
	assert.NotContains(t, text, "lists a session")
}

// The gate that the tool rig mocks: an own reader is asked again as a run, an unread gate says so.
func TestMCP_AssignTask_NoSessionListedAsksTheTextGateForARun(t *testing.T) {
	for name, c := range map[string]struct {
		session, run error
		want         string
	}{
		"an own reader of a changed text": {session: taskread.ErrOwnReader, run: errx.Conflict("its text changed after it was read"), want: "start_run refuses it too: "},
		"the gate cannot be read":         {session: errors.New("no primary"), want: "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGateToolRig(t)
			who := mocks.NewOrchestrators(t)
			who.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return(nil, nil).Once()
			g.orchestrators = who
			g.as = asToken(&apitokenmodel.Token{
				RunID: "r1", RunRole: apitokenmodel.RoleOrchestrator, ProjectKey: g.project.Key, ProjectID: g.project.ID.Hex(),
				Scopes: []string{apitokenmodel.ScopeTasksRead, apitokenmodel.ScopeTasksWrite},
			})
			g.looks("s-codex", taskread.Pass{}, c.session)
			if c.run != nil {
				g.reader.EXPECT().Check(mock.Anything, mock.Anything, "").Return(taskread.Pass{}, c.run).Once()
			}
			g.start()

			text := g.refused("assign_task", g.assignArgs())
			assert.Contains(t, text, c.want)
			assert.NotContains(t, text, "use start_run")
		})
	}
}
