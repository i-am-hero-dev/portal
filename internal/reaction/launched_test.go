package reaction

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/workflow"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/temporaltest"
)

// The time of a Codex review is over just when its replaced commit counts again.
func TestACodexReviewThatRanOutStartsAnew(t *testing.T) {
	d, env := codexDesk(tasktier.HoldsBoth, "codex-one"), temporaltest.NewEnv()
	k := &Worker{Reviewer: &Reviewer{Records: d, Authors: d, Runs: d}, Effects: &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d}}
	k.Codex = &Codex{Records: d, Sessions: d, Room: d, Effects: k.Effects}
	k.Register(env)
	env.RegisterDelayedCallback(func() {
		d.r.Stale = true
		env.SignalWorkflow(launchSignal, nil)
	}, CodexTime-time.Second)
	env.ExecuteWorkflow(CodexWorkflowName, Input{TenantID: "alice", ID: d.r.ID.Hex()})
	var anew *workflow.ContinueAsNewError
	require.ErrorAs(t, env.GetWorkflowError(), &anew)
}

// The commit of a review was replaced and is the current one again, and the workflow of
// before is still there. The launch finds it running, so it has to start the review anew.
func TestAReviewThatCountsAgainGetsAReviewer(t *testing.T) {
	ends := map[string]struct {
		launch bool
		change func(d *desk)
	}{
		"launched again":             {true, func(d *desk) { d.r.Attempts = nil }},
		"replaced, not launched yet": {false, func(d *desk) { d.r.Stale = true }},
		"settled":                    {false, func(d *desk) { d.settle(taskmodel.ReviewOK) }},
	}
	for kind, d := range map[string]func() *desk{
		WorkflowName:      func() *desk { return newDesk(tasktier.HoldsBoth) },
		CodexWorkflowName: func() *desk { return codexDesk(tasktier.HoldsBoth, "codex-one") },
	} {
		for name, tc := range ends {
			if kind == CodexWorkflowName && tc.launch { // it asks the next session by itself, unless it saw the record replaced
				tc.change = func(d *desk) { d.r.Stale = true }
			}
			t.Run(kind+", "+name, func(t *testing.T) {
				d, env := d(), temporaltest.NewEnv()
				k := &Worker{
					Reviewer: &Reviewer{Records: d, Authors: d, Runs: d},
					Effects:  &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d},
				}
				k.Codex = &Codex{Records: d, Sessions: d, Room: d, Effects: k.Effects}
				k.Register(env)
				env.RegisterDelayedCallback(func() { env.SignalWorkflow(launchSignal, nil) }, 0) // the launch that started it
				env.RegisterDelayedCallback(func() {
					tc.change(d)
					if tc.launch {
						env.SignalWorkflow(launchSignal, nil)
					}
					env.SignalWorkflow(VerdictSignal, nil)
				}, 5*time.Minute+time.Second)
				env.ExecuteWorkflow(kind, Input{TenantID: "alice", ID: d.r.ID.Hex()})
				require.True(t, env.IsWorkflowCompleted())
				var anew *workflow.ContinueAsNewError
				if !tc.launch {
					require.NoError(t, env.GetWorkflowError())
					return
				}
				require.ErrorAs(t, env.GetWorkflowError(), &anew)
				assert.Equal(t, kind, anew.WorkflowType.Name)
			})
		}
	}
}
