package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/delivery/model"
)

// While the second run goes on the task page must not say that the first one was cut off.
func TestSetup_TheGateWhileTheSecondRunGoes(t *testing.T) {
	for name, byPerson := range map[string]bool{"started by iamhero": false, "started by a person": true} {
		w := setupWorld(t, atLogin)
		w.recs.rec.PRs = []model.PR{{Repo: "alice/portal", Number: 7, State: model.PROpen, HeadSHA: sha1}}
		if !byPerson {
			w.reserves("+a", "-a")
			w.run(t)
		}
		w.newRun(150, "in_progress", "", "")

		assert.Equal(t, ActionWait, w.run(t).Action, name)

		state, reason := w.gate(model.GateCI)
		assert.Equal(t, model.GateWaits, state, name)
		assert.Equal(t, "a check got no result, and its next run goes on", reason, name)
	}
}
