package mcpserver_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

var openOfWork = []orchestrator.Session{{ID: "s-codex", Name: "codex executor"}, {ID: "s-free"}, {ID: "s-codex-2"}}

// A run of the orchestrator starts a review only by a session that may review, and the
// refusal names those of them that are open. The owner's own key is not limited.
func TestMCP_StartReview_TheOrchestratorNamesListedReviewersOnly(t *testing.T) {
	for name, c := range map[string]struct {
		may     []string
		session string
		fits    string // what the refusal names, "" when the review is started
	}{
		"may review":                 {[]string{"s-free"}, "s-free", ""},
		"may not":                    {[]string{"s-codex", "s-free"}, "s-codex-2", `s-codex "codex executor"; s-free`},
		"no session is used":         {nil, "s-codex-2", "none"},
		"the listed one is not open": {[]string{"s-gone"}, "s-codex-2", "none is open now"},
	} {
		t.Run(name, func(t *testing.T) {
			h, who := runRig(t)
			h.open = append(h.open, h.openSession("s-free", ""), h.openSession("s-codex-2", ""))
			h.work.Status = taskmodel.StatusReview
			who.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
			who.EXPECT().ReviewSessions(mock.Anything, h.project.ID).Return(c.may, nil)
			who.EXPECT().OpenSessions(mock.Anything, h.project.ID).Return(openOfWork, nil).Maybe()
			h.withOrchestrators(who)
			args := map[string]any{"task_key": "WORK-1", "sha": handSHA, "reviewer": "Opus", "session_id": c.session}
			if c.fits == "" {
				h.startsHold()
				h.must("start_review", args)
				return
			}
			text := h.refused("start_review", args)
			assert.Contains(t, text, "session "+c.session+" does not review by the orchestrator settings")
			assert.Contains(t, text, "Sessions that may review: "+c.fits+".")

			h.as = ownerKey(h.orchestratorToken().Scopes)
			h.startsHold()
			h.must("start_review", args)
		})
	}
}

// writing is a run rig whose settings list these sessions.
func writing(t *testing.T, tasks, reviews *[]string) *handRig {
	t.Helper()
	h, who := runRig(t)
	h.open = append(h.open, h.openSession("s-free", ""), h.openSession("s-codex-2", ""))
	h.open[0].MCPCallers = []string{"res#7-400-8"}
	who.EXPECT().Silent(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().SilentOf(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().TaskSessions(mock.Anything, h.project.ID).RunAndReturn(listsNow(tasks))
	who.EXPECT().ReviewSessions(mock.Anything, h.project.ID).RunAndReturn(listsNow(reviews))
	who.EXPECT().OpenSessions(mock.Anything, h.project.ID).Return(openOfWork, nil).Maybe()
	h.withOrchestrators(who)
	return h
}

func (h *handRig) message(session string) map[string]any {
	return map[string]any{"task_key": "WORK-1", "session_id": session, "text": "WORK-1 is yours"}
}

// A run writes only to a session that the settings use, for tasks or for reviews; the
// owner's own key is not limited.
func TestMCP_SendSessionMessage_TheOrchestratorWritesToSessionsItUses(t *testing.T) {
	tasks, reviews := []string{"s-free"}, []string{"s-codex"}
	h := writing(t, &tasks, &reviews)

	text := h.refused("send_session_message", h.message("s-codex-2"))
	assert.Contains(t, text, "session s-codex-2 is not used by the orchestrator settings of this project and does not hold WORK-1; nothing was sent.")
	assert.Contains(t, text, `Sessions it may write to: s-free; s-codex "codex executor".`)

	h.sends("s-codex", nil)
	h.must("send_session_message", h.message("s-codex")) // for reviews
	tasks, reviews = []string{"s-codex"}, []string{"s-free"}
	h.sends("s-codex", nil)
	h.must("send_session_message", h.message("s-codex")) // for tasks

	h.as = ownerKey(h.orchestratorToken().Scopes)
	h.sends("s-codex-2", nil)
	h.must("send_session_message", h.message("s-codex-2"))
}

// A message about no task names the project and reaches the same sessions, but nobody for
// holding a task.
func TestMCP_SendSessionMessage_TheOrchestratorWritesAboutNoTask(t *testing.T) {
	tasks, reviews := []string{"s-codex"}, []string{}
	h := writing(t, &tasks, &reviews)
	to := func(session, project string) map[string]any {
		return map[string]any{"session_id": session, "text": "Do you still run?", "project_key": project}
	}
	assert.Contains(t, h.refused("send_session_message", map[string]any{"session_id": "s-codex", "text": "Do you still run?"}),
		"without task_key: pass task_key of a task of project WORK, or, for a message about no task, project_key WORK")

	text := h.refused("send_session_message", to("s-codex-2", "WORK"))
	assert.Contains(t, text, "session s-codex-2 is not used by the orchestrator settings of this project; nothing was sent.")
	assert.Contains(t, text, `Sessions it may write to: s-codex "codex executor".`)

	h.sends("s-codex", nil)
	h.must("send_session_message", to("s-codex", "WORK"))
}

// The claim says who holds a task, also when the settings use no session at all.
func TestMCP_SendSessionMessage_TheOrchestratorWritesToTheHolder(t *testing.T) {
	tasks, reviews := []string{}, []string{}
	h := writing(t, &tasks, &reviews)
	heldBy := func(actorID string) {
		h.work.Claim = &taskmodel.Claim{ActorID: actorID, ExpiresAt: utc.Now().Add(time.Hour)}
	}
	heldBy("res#7-400-8") // the process of s-codex

	const holder = `Sessions it may write to: s-codex "codex executor".`
	assert.Contains(t, h.refused("send_session_message", h.message("s-codex-2")), holder)
	tasks = []string{"s-codex"}
	assert.Contains(t, h.refused("send_session_message", h.message("s-codex-2")), holder, "listed and holding: named once")
	tasks = []string{}
	h.sends("s-codex", nil)
	h.must("send_session_message", h.message("s-codex"))

	heldBy("tok#s-codex-2")
	assert.Contains(t, h.refused("send_session_message", h.message("s-codex")), "does not hold WORK-1")
	h.sends("s-codex-2", nil)
	h.must("send_session_message", h.message("s-codex-2"))
}
