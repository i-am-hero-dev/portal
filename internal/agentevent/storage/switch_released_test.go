//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
)

// B's release has ended B and not opened A yet. A is released, and the session goes on before
// A's interval is there.
func TestSwitchInterval_ReleasedBeforeItWasOpened(t *testing.T) {
	for name, then := range map[string]func(r *releaseRig){
		"a claim": func(r *releaseRig) { r.claim(130, "C") },
		"the end": func(r *releaseRig) { r.hook(130, "SessionEnd", "", "") },
	} {
		t.Run(name, func(t *testing.T) {
			r, db := withFaults(t)
			r.claim(0, "A")
			r.claim(60, "B")
			r.tasks["B"].Claim = nil
			ran := false
			db.After("agent_session_tasks", 1, func() {
				ran = true
				r.release(122, "A", byTool)
				then(r)
			})
			require.NoError(t, r.svc.EndTask(r.ctx, "s1", model.Binding{TaskID: r.tasks["B"].ID, TaskKey: "B"}, r.at(120)))
			require.True(t, ran)

			assert.Contains(t, r.covers(121), "A")
			assert.NotContains(t, r.covers(125), "A")
		})
	}
}
