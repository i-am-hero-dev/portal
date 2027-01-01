package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Stop pressed on a card from before the agent ended: the card that comes back
// says in plain view why nothing was stopped, and offers no Stop any more.
func TestCard_StopOfARunWhoseAgentHasEnded(t *testing.T) {
	r := newRig().on()
	r.st.Status, r.st.Running = orchestrator.StatusRunning, &model.Run{At: utc.Now()}
	r.st.Live = &orchestrator.LiveRun{Machine: "laptop", Ended: true}
	r.err = errx.Conflict("The agent of this run has already ended.")
	code, html := r.do(t, http.MethodPost, "/orchestrator/stop", nil)
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, html, "its session: the agent has ended, the session closes by itself within 3 minutes")
	assert.NotContains(t, html, "orchestrator-stop")
}
