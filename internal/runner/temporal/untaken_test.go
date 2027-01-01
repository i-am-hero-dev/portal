package temporal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/runner/model"
)

func TestWhyUntaken(t *testing.T) {
	now := time.Date(2026, 12, 29, 3, 47, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	for name, c := range map[string]struct {
		rn   *model.Runner
		want string
	}{
		"asleep":           {&model.Runner{LastSeenAt: ago(11 * time.Minute), LastLeaseAt: ago(11 * time.Minute)}, "studio last asked for work at 2026-12-29 03:36:00 UTC and is silent now: it may be asleep, switched off"},
		"full":             {&model.Runner{LastSeenAt: ago(time.Second), LastLeaseAt: ago(9 * time.Minute)}, "studio last asked for work at 2026-12-29 03:38:00 UTC, and it is online: it may have been asleep until now, or take no work"},
		"asks for others":  {&model.Runner{LastSeenAt: ago(time.Second), LastLeaseAt: ago(20 * time.Second)}, "studio last asked for work at 2026-12-29 03:46:40 UTC, and it is online: the answer may have been lost, it may not be able"},
		"never asked":      {&model.Runner{LastSeenAt: ago(time.Second)}, "studio has not asked for work yet, and it is online"},
		"silent, no asked": {&model.Runner{}, "studio has not asked for work yet and is silent now"},
		"revoked":          {&model.Runner{RevokedAt: ago(time.Minute), LastLeaseAt: ago(time.Minute)}, "studio was revoked"},
		"none":             {nil, "no machine is paired"},
	} {
		if c.rn != nil {
			c.rn.Name = "studio"
		}
		assert.Contains(t, whyUntaken(c.rn, now), c.want, name)
	}
}

type oneMachine struct {
	rn  *model.Runner
	err error
}

func (m oneMachine) ExpectedToTake(context.Context, *model.Run) (*model.Runner, error) {
	return m.rn, m.err
}

// Only a run that nobody took names a machine, and it ends also without the name.
func TestUntaken(t *testing.T) {
	queued, running := &model.Run{State: model.RunQueued}, &model.Run{State: model.RunRunning}
	for name, c := range map[string]struct {
		m    Machines
		r    *model.Run
		want string
	}{
		"queued":     {oneMachine{rn: &model.Runner{Name: "studio"}}, queued, "why: studio has not asked for work yet and is silent now: it may be asleep, switched off or without a network"},
		"running":    {oneMachine{rn: &model.Runner{Name: "studio"}}, running, "why"},
		"not read":   {oneMachine{err: errors.New("mongo is away")}, queued, "why"},
		"nobody set": {nil, queued, "why"},
	} {
		a := NewActivities(nil, nil)
		a.SetMachines(c.m)
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestActivityEnvironment()
		say := func(ctx context.Context) (string, error) { return a.untaken(ctx, c.r, "why"), nil }
		env.RegisterActivity(say)
		val, err := env.ExecuteActivity(say)
		require.NoError(t, err, name)
		var got string
		require.NoError(t, val.Get(&got))
		assert.Equal(t, c.want, got, name)
	}
}
