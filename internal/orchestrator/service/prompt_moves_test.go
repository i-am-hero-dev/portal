package service_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/runner/proto"
)

// prompted starts a run and returns its first message.
func (w *world) prompted() string {
	r := w.runners()
	w.on()
	_, err := w.svc.StartOwn(w.ctx, w.project, "the heartbeat")
	require.NoError(w.t, err)
	return r.started[0].Prompt
}

// lineOf is the rest of the line of the prompt that starts with label.
func lineOf(t *testing.T, prompt, label string) string {
	_, rest, ok := strings.Cut(prompt, label)
	require.True(t, ok)
	out, _, _ := strings.Cut(rest, "\n")
	return out
}

// What to move and what nobody has are read in storage; here is how the run is told.
func TestStartOwn_NamesWhatToMoveAndWhatNobodyHas(t *testing.T) {
	w := newWorld(t)
	w.moves = orchestrator.Moves{Tasks: []orchestrator.Handed{{TaskKey: "DEMO-2", SessionID: "busy"}, {TaskKey: "DEMO-3", SessionID: "busy"}}, Free: []string{"s1", "idle"}}
	w.nobody = []orchestrator.Unassigned{{TaskKey: "DEMO-4", Priority: "critical"}, {TaskKey: "DEMO-5", Priority: "low"}}
	prompt := w.prompted()
	assert.Equal(t, "DEMO-2 waits unclaimed for session busy, which is busy; DEMO-3 waits unclaimed for session busy, which is busy. Free now: s1, idle.", lineOf(t, prompt, "- To move: "))
	assert.Equal(t, "DEMO-4 critical; DEMO-5 low.", lineOf(t, prompt, `- Nobody has: `))
	assert.Less(t, len(prompt), proto.MaxSessionEventBytes, "a runner that knows no rules gets them in the same message")
}

// Nobody is free: there is nowhere to move it.
func TestStartOwn_NothingToMove(t *testing.T) {
	w := newWorld(t)
	w.moves = orchestrator.Moves{Tasks: []orchestrator.Handed{{TaskKey: "DEMO-2", SessionID: "busy"}}}
	assert.Equal(t, "nothing.", lineOf(t, w.prompted(), "- To move: "))
}
